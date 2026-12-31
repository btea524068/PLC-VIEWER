package main

import (
	"embed"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const version = "2.0.0"
const appID = "plcmonitor"

//go:embed web
var webFS embed.FS

type App struct {
	mu    sync.Mutex
	db    *DB
	store Store
	eng   *Engine
	port  int
	quit  chan struct{}
	off   bool // 網頁上可否按「安全關機」（樹莓派版）
}

func (a *App) project(id string) *Project {
	for _, p := range a.db.Projects {
		if p.ID == id {
			return p
		}
	}
	return nil
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func decode(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 20<<20)).Decode(v)
}

func (a *App) stateLocked() map[string]any {
	list := []map[string]string{}
	for _, p := range a.db.Projects {
		list = append(list, map[string]string{"id": p.ID, "name": p.Name})
	}
	return map[string]any{"projects": list, "project": a.project(a.db.Active), "version": version, "poweroff": a.off}
}

// commit saves and pushes the active project to the engine. Caller holds a.mu.
func (a *App) commit(w http.ResponseWriter) {
	if err := a.store.Save(a.db); err != nil {
		fail(w, 500, "存檔失敗："+err.Error())
		return
	}
	a.eng.Apply(snapshot(a.project(a.db.Active)))
	reply(w, a.stateLocked())
}

func snapshot(p *Project) Project {
	var c Project
	b, _ := json.Marshal(p)
	json.Unmarshal(b, &c)
	return c
}

// freeName keeps project names unique so the switch list is never ambiguous.
func (a *App) freeName(name, self string) string {
	out := name
	for n := 2; ; n++ {
		used := false
		for _, p := range a.db.Projects {
			used = used || (p.ID != self && p.Name == out)
		}
		if !used {
			return out
		}
		out = fmt.Sprintf("%s (%d)", name, n)
	}
}

func localIPs() []string {
	var out []string
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		low := strings.ToLower(i.Name)
		if strings.Contains(low, "vethernet") || strings.Contains(low, "virtual") || strings.HasPrefix(low, "docker") {
			continue
		}
		ad, _ := i.Addrs()
		for _, x := range ad {
			if n, ok := x.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() {
				out = append(out, n.IP.String())
			}
		}
	}
	return out
}

func (a *App) routes() http.Handler {
	m := http.NewServeMux()
	web, _ := fs.Sub(webFS, "web")
	m.Handle("/", http.FileServer(http.FS(web)))
	m.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]string{"app": appID, "version": version})
	})
	m.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		reply(w, a.stateLocked())
	})
	m.HandleFunc("GET /api/net", func(w http.ResponseWriter, r *http.Request) {
		list := []map[string]string{}
		for _, ip := range localIPs() {
			u := fmt.Sprintf("http://%s:%d", ip, a.port)
			list = append(list, map[string]string{"url": u})
		}
		reply(w, list)
	})
	m.HandleFunc("POST /api/poll", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Items []Item
			Holds []string
		}
		if decode(r, &q) != nil {
			fail(w, 400, "資料錯誤")
			return
		}
		out := a.eng.Poll(q.Items, q.Holds)
		a.mu.Lock()
		p := a.project(a.db.Active)
		out["active"], out["rev"], out["projects"] = p.ID, p.Rev, len(a.db.Projects)
		a.mu.Unlock()
		reply(w, out)
	})
	m.HandleFunc("POST /api/project/save", func(w http.ResponseWriter, r *http.Request) {
		p := &Project{}
		if decode(r, p) != nil {
			fail(w, 400, "資料錯誤")
			return
		}
		p.fill()
		a.mu.Lock()
		defer a.mu.Unlock()
		old := a.project(p.ID)
		if old == nil || old.ID != a.db.Active {
			fail(w, 409, "目前專案已被切換，請重新整理後再改")
			return
		}
		if old.Rev != p.Rev {
			fail(w, 409, "資料已被另一台裝置修改，畫面已更新，請再改一次")
			return
		}
		if err := p.validate(); err != nil {
			fail(w, 400, err.Error())
			return
		}
		p.Rev++
		*old = *p
		a.commit(w)
	})
	m.HandleFunc("POST /api/projects", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Op, ID, Name string
			Data         *Project
		}
		if decode(r, &q) != nil {
			fail(w, 400, "資料錯誤")
			return
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		name := strings.TrimSpace(q.Name)
		switch q.Op {
		case "new", "copy", "import":
			p := &Project{}
			if q.Op == "copy" {
				src := a.project(q.ID)
				if src == nil {
					fail(w, 404, "找不到專案")
					return
				}
				c := snapshot(src)
				p = &c
			} else if q.Op == "import" {
				if q.Data == nil {
					fail(w, 400, "匯入檔沒有內容")
					return
				}
				p = q.Data
			}
			p.ID, p.Rev = newID(), 0
			if name != "" {
				p.Name = name
			}
			p.Name = a.freeName(p.Name, "")
			p.fill()
			if err := p.validate(); err != nil {
				fail(w, 400, err.Error())
				return
			}
			a.db.Projects = append(a.db.Projects, p)
			a.db.Active = p.ID
		case "switch":
			if a.project(q.ID) == nil {
				fail(w, 404, "找不到專案")
				return
			}
			a.db.Active = q.ID
		case "rename":
			p := a.project(q.ID)
			if p == nil || name == "" {
				fail(w, 400, "名稱不能空白")
				return
			}
			p.Name, p.Rev = a.freeName(name, p.ID), p.Rev+1
		case "delete":
			if len(a.db.Projects) < 2 {
				fail(w, 400, "至少要保留一個專案")
				return
			}
			for i, p := range a.db.Projects {
				if p.ID == q.ID {
					a.db.Projects = append(a.db.Projects[:i], a.db.Projects[i+1:]...)
					break
				}
			}
			if a.project(a.db.Active) == nil {
				a.db.Active = a.db.Projects[0].ID
			}
		default:
			fail(w, 400, "不支援的操作")
			return
		}
		a.commit(w)
	})
	m.HandleFunc("POST /api/seq", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			PLC, Start string
			Count      int
		}
		decode(r, &q)
		a.mu.Lock()
		c := a.project(a.db.Active).plc(q.PLC)
		var cfg PLC
		if c != nil {
			cfg = *c
		}
		a.mu.Unlock()
		if c == nil {
			fail(w, 400, "請先在設定頁新增 PLC")
			return
		}
		list, err := seq(q.Start, q.Count, cfg.Model, cfg.Remote)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		reply(w, list)
	})
	write := func(w http.ResponseWriter, err error) {
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		reply(w, map[string]bool{"ok": true})
	}
	m.HandleFunc("POST /api/toggle", func(w http.ResponseWriter, r *http.Request) {
		var q struct{ PLC, Dev string }
		decode(r, &q)
		write(w, a.eng.Toggle(q.PLC, q.Dev))
	})
	m.HandleFunc("POST /api/value", func(w http.ResponseWriter, r *http.Request) {
		var q struct{ PLC, Dev, Type, Format, Value string }
		decode(r, &q)
		write(w, a.eng.WriteValue(q.PLC, q.Dev, q.Type, q.Format, q.Value))
	})
	m.HandleFunc("POST /api/hold", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			PLC, Dev, ID string
			Down         bool
		}
		if decode(r, &q) != nil || q.ID == "" {
			fail(w, 400, "資料錯誤")
			return
		}
		if q.Down {
			write(w, a.eng.Down(q.PLC, q.Dev, q.ID))
			return
		}
		a.eng.Up(q.ID)
		write(w, nil)
	})
	m.HandleFunc("GET /api/history", func(w http.ResponseWriter, r *http.Request) { reply(w, a.eng.History()) })
	m.HandleFunc("POST /api/history/clear", func(w http.ResponseWriter, r *http.Request) {
		a.eng.ClearHistory()
		write(w, nil)
	})
	m.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		var list []EvInfo
		a.eng.Events(func(rc *Recorder) { list = rc.list() })
		reply(w, list)
	})
	// 鎖內只拿記憶體快照或路徑，讀檔在鎖外做
	loadEvent := func(id string) (ev *Event, err error) {
		var path string
		a.eng.Events(func(rc *Recorder) { ev, path, err = rc.memory(id) })
		if err == nil && ev == nil {
			ev, err = readEvent(path)
		}
		return
	}
	m.HandleFunc("GET /api/event", func(w http.ResponseWriter, r *http.Request) {
		ev, err := loadEvent(r.URL.Query().Get("id"))
		if err != nil {
			fail(w, 404, err.Error())
			return
		}
		reply(w, ev)
	})
	m.HandleFunc("GET /api/event/csv", func(w http.ResponseWriter, r *http.Request) {
		ev, err := loadEvent(r.URL.Query().Get("id"))
		if err != nil {
			fail(w, 404, err.Error())
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		io.WriteString(w, "\ufeff")
		c := csv.NewWriter(w)
		c.UseCRLF = true
		for _, row := range ev.table() {
			for i, s := range row { // 避免 Excel 把名稱當公式
				if _, e := strconv.ParseFloat(s, 64); e != nil && s != "" && strings.ContainsRune("=+-@", rune(s[0])) {
					row[i] = "'" + s
				}
			}
			c.Write(row)
		}
		c.Flush()
	})
	m.HandleFunc("POST /api/event/delete", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			ID  string
			All bool
		}
		decode(r, &q)
		var err error
		a.eng.Events(func(rc *Recorder) {
			if q.All {
				for _, e := range rc.list() {
					rc.remove(e.ID)
				}
				return
			}
			err = rc.remove(q.ID)
		})
		write(w, err)
	})
	m.HandleFunc("POST /api/event/import", func(w http.ResponseWriter, r *http.Request) {
		ev := &Event{}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 40<<20)).Decode(ev) != nil {
			fail(w, 400, "這不是本系統匯出的異常記錄檔")
			return
		}
		var err error
		a.eng.Events(func(rc *Recorder) { err = rc.importEvent(ev) })
		write(w, err)
	})
	m.HandleFunc("POST /api/poweroff", func(w http.ResponseWriter, r *http.Request) {
		if !a.off {
			fail(w, 403, "這台不支援從網頁關機")
			return
		}
		a.eng.Shutdown()
		if out, err := exec.Command("sudo", "-n", "/usr/sbin/poweroff").CombinedOutput(); err != nil {
			fail(w, 500, "關機失敗："+strings.TrimSpace(string(out))+" "+err.Error())
			return
		}
		reply(w, map[string]bool{"ok": true})
	})
	m.HandleFunc("POST /api/import", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
		var data []byte
		name := "paste.txt"
		if f, h, err := r.FormFile("file"); err == nil {
			data, _ = io.ReadAll(f)
			name = h.Filename
		} else {
			data = []byte(r.FormValue("text"))
		}
		a.mu.Lock()
		p := snapshot(a.project(a.db.Active))
		a.mu.Unlock()
		rows, err := parseImport(name, data, &p, r.FormValue("plc"))
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		reply(w, rows)
	})
	m.HandleFunc("POST /api/xlsx", func(w http.ResponseWriter, r *http.Request) {
		var rows []NameEnt
		if decode(r, &rows) != nil {
			fail(w, 400, "資料錯誤")
			return
		}
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		writeXlsx(w, rows)
	})
	m.HandleFunc("POST /api/quit", func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if !net.ParseIP(host).IsLoopback() {
			fail(w, 403, "只能在執行程式的那台電腦上結束")
			return
		}
		write(w, nil)
		select {
		case a.quit <- struct{}{}:
		default:
		}
	})
	hostname, _ := os.Hostname()
	// LAN only, no password: still refuse other web sites driving this API through the user's browser.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Host
		if x, _, err := net.SplitHostPort(h); err == nil {
			h = x
		}
		ip := net.ParseIP(strings.Trim(h, "[]"))
		if !(ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) || h == "localhost" || strings.EqualFold(h, hostname) || strings.EqualFold(h, hostname+".local")) {
			fail(w, 403, "只允許區域網路使用")
			return
		}
		if remote, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
			rip := net.ParseIP(remote)
			if rip != nil && !(rip.IsPrivate() || rip.IsLoopback() || rip.IsLinkLocalUnicast()) {
				fail(w, 403, "只允許區域網路使用")
				return
			}
		}
		if r.Method == "POST" && r.Header.Get("X-App") != appID {
			fail(w, 403, "拒絕")
			return
		}
		m.ServeHTTP(w, r)
	})
}

func openBrowser(url string) {
	if runtime.GOOS == "windows" {
		exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	} else {
		exec.Command("xdg-open", url).Start()
	}
}

func main() {
	exe, _ := os.Executable()
	port := flag.Int("port", 8080, "網頁埠號")
	dir := flag.String("data", filepath.Join(filepath.Dir(exe), "資料"), "資料資料夾")
	noBrowser := flag.Bool("nobrowser", false, "啟動時不開瀏覽器")
	poweroff := flag.Bool("poweroff", false, "允許從網頁安全關機（Linux 服務用）")
	flag.Parse()

	var ln net.Listener
	var err error
	for p := *port; p < *port+10; p++ {
		// already running? just open it
		c := http.Client{Timeout: 400 * time.Millisecond}
		if res, e := c.Get(fmt.Sprintf("http://127.0.0.1:%d/api/ping", p)); e == nil {
			var v map[string]string
			json.NewDecoder(res.Body).Decode(&v)
			res.Body.Close()
			if v["app"] == appID {
				fmt.Println("程式已經在執行中。")
				if !*noBrowser {
					openBrowser(fmt.Sprintf("http://127.0.0.1:%d", p))
				}
				return
			}
			continue
		}
		if ln, err = net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", p)); err == nil {
			*port = p
			break
		}
	}
	die := func(msg string) {
		fmt.Println(msg)
		fmt.Println("按 Enter 結束")
		fmt.Scanln()
		os.Exit(1)
	}
	if ln == nil {
		die(fmt.Sprintf("無法開啟網頁埠號：%v", err))
	}
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		die("無法建立資料夾：" + err.Error())
	}
	a := &App{store: Store{*dir}, eng: NewEngine(*dir), port: *port, quit: make(chan struct{}, 1), off: *poweroff && runtime.GOOS == "linux"}
	if a.db, err = a.store.Load(); err != nil {
		die(err.Error())
	}
	if a.project(a.db.Active) == nil {
		a.db.Active = a.db.Projects[0].ID
	}
	a.eng.Apply(snapshot(a.project(a.db.Active)))
	srv := &http.Server{Handler: a.routes(), ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)

	local := fmt.Sprintf("http://127.0.0.1:%d", *port)
	fmt.Printf("三菱PLC監控系統 v%s 執行中（關掉這個視窗就會結束）\n\n本機：%s\n", version, local)
	for _, ip := range localIPs() {
		fmt.Printf("手機／其他電腦：http://%s:%d\n", ip, *port)
	}
	if !*noBrowser {
		openBrowser(local)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case <-sig:
	case <-a.quit:
		time.Sleep(200 * time.Millisecond)
	}
	a.eng.Shutdown()
}
