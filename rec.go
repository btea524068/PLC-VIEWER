package main

// 異常記錄：平常把「擷取項目」的值放在記憶體的環形緩衝區，異常一出現就把之前的資料存下來，
// 再繼續錄到「異常後」時間到為止。時間差用單調時鐘計算，系統校時不會弄亂順序。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"
)

const (
	maxRecItems  = 200
	maxRecSec    = 300
	minInterval  = 200 // ms
	maxInterval  = 10000
	maxEvents    = 200
	maxEventByte = 500 << 20
)

type RecItem struct {
	ID     string `json:"id"`
	Part   string `json:"part"`
	PLC    string `json:"plc"`
	Dev    string `json:"dev"`
	Type   string `json:"type"`
	Format string `json:"format"`
	Name   string `json:"name"`
}

func (r RecItem) item() Item {
	t := r.Type
	if t == "" {
		t = "bit"
	}
	return Item{r.PLC, r.Dev, t, r.Format}
}

type RecCfg struct {
	Before   int `json:"before"`   // 秒
	After    int `json:"after"`    // 秒
	Interval int `json:"interval"` // 毫秒
}

func (c *RecCfg) fill() {
	if c.Interval == 0 {
		*c = RecCfg{Before: 30, After: 10, Interval: 500}
	}
}

func (c RecCfg) validate() error {
	if c.Before < 0 || c.Before > maxRecSec || c.After < 0 || c.After > maxRecSec {
		return fmt.Errorf("異常前、後的時間須為 0～%d 秒", maxRecSec)
	}
	if c.Interval < minInterval || c.Interval > maxInterval {
		return fmt.Errorf("取樣間隔須為 %.1f～%d 秒", float64(minInterval)/1000, maxInterval/1000)
	}
	return nil
}

type EvItem struct {
	Part string `json:"part"`
	PLC  string `json:"plc"` // PLC 名稱
	Dev  string `json:"dev"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type EvInfo struct {
	ID       string `json:"id"`
	Alarm    string `json:"alarm"`
	PLC      string `json:"plc"`
	Dev      string `json:"dev"`
	Name     string `json:"name"`
	At       int64  `json:"at"`
	Before   int    `json:"before"`
	After    int    `json:"after"`
	Interval int    `json:"interval"`
	Done     bool   `json:"done"`
}

// Event 一筆異常記錄。C[i] 是第 i 個項目的變化點 [取樣序號, 值]，值 "" 代表讀不到。
type Event struct {
	EvInfo
	App   string     `json:"app"`
	Items []EvItem   `json:"items"`
	T     []int      `json:"t"` // 各取樣相對異常瞬間的毫秒
	C     [][][2]any `json:"c"`
}

func (ev *Event) add(ms int, v []string, last []string) {
	n := len(ev.T)
	ev.T = append(ev.T, ms)
	for i := range ev.C {
		if n == 0 || v[i] != last[i] {
			ev.C[i] = append(ev.C[i], [2]any{n, v[i]})
		}
		last[i] = v[i]
	}
}

type sample struct {
	at time.Time
	v  []string
}

type capture struct {
	ev   *Event
	at   time.Time
	last []string
}

type Recorder struct {
	dir   string // 目前專案的資料夾
	items []RecItem
	cfg   RecCfg
	names []EvItem
	ring  []sample
	next  time.Time
	open  []*capture
	infos map[string]EvInfo // 清單快取，避免每次重讀所有檔案
}

var evID = regexp.MustCompile(`^[0-9a-f]{12}$`)

func (r *Recorder) path(id string) string { return filepath.Join(r.dir, id+".json") }

// writer 在背景寫檔：大筆紀錄的轉檔與寫入不佔用引擎的鎖（否則按住中的按鈕會逾時放開）。
type writer struct {
	mu    sync.Mutex
	wake  chan struct{}
	queue map[string]*Event // 路徑 -> 尚未寫入的最新內容
	order []string
}

var disk = newWriter()

func newWriter() *writer {
	w := &writer{wake: make(chan struct{}, 1), queue: map[string]*Event{}}
	go func() {
		for range w.wake {
			for w.step() {
			}
		}
	}()
	return w
}

func (w *writer) put(path string, ev *Event) {
	w.mu.Lock()
	if w.queue[path] == nil {
		w.order = append(w.order, path)
	}
	w.queue[path] = ev
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *writer) get(path string) *Event {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.queue[path]
}

// drop 刪除紀錄時一併取消待寫入的內容，避免刪掉又被寫回來。
func (w *writer) drop(path string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	queued := w.queue[path] != nil
	delete(w.queue, path)
	err := os.Remove(path)
	if queued && os.IsNotExist(err) {
		return nil
	}
	return err
}

func (w *writer) step() bool {
	w.mu.Lock()
	if len(w.order) == 0 {
		w.mu.Unlock()
		return false
	}
	path := w.order[0]
	w.order = w.order[1:]
	ev := w.queue[path]
	w.mu.Unlock()
	if ev == nil {
		return true
	}
	b, _ := json.Marshal(ev)
	w.mu.Lock() // 只在換檔名的瞬間鎖住
	defer w.mu.Unlock()
	switch w.queue[path] {
	case ev:
		delete(w.queue, path)
	case nil:
		return true // 寫之前被刪掉了
	default:
		w.order = append(w.order, path) // 有更新的版本，等下一輪
	}
	err := os.MkdirAll(filepath.Dir(path), 0o755)
	if err == nil {
		err = writeFileAtomic(path, b)
	}
	if err != nil {
		fmt.Println("異常記錄存檔失敗：", err)
	}
	return true
}

// wait 等所有紀錄寫完（結束程式前）。
func (w *writer) wait() {
	for i := 0; i < 600; i++ {
		w.mu.Lock()
		n := len(w.queue)
		w.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// snapshot 淺層複製：之後的取樣只會往後接，不會改到已經有的資料。
func (ev *Event) snapshot() *Event {
	c := *ev
	c.C = append([][][2]any{}, ev.C...)
	return &c
}

func (r *Recorder) save(ev *Event) {
	if r.infos != nil {
		r.infos[ev.ID] = ev.EvInfo
	}
	disk.put(r.path(ev.ID), ev.snapshot())
}

// configure 換專案或改了擷取設定時呼叫。錄到一半的紀錄先收尾。
func (r *Recorder) configure(dir string, p Project) {
	same := dir == r.dir && r.cfg == p.RecCfg && len(r.items) == len(p.Rec)
	if same {
		for i := range p.Rec {
			same = same && r.items[i] == p.Rec[i]
		}
	}
	if same {
		return
	}
	r.flush()
	if dir != r.dir {
		r.infos = nil
	}
	r.dir, r.cfg, r.ring, r.next = dir, p.RecCfg, nil, time.Time{}
	r.items = append([]RecItem{}, p.Rec...)
	r.names = []EvItem{}
	for _, it := range r.items {
		name := it.PLC
		if c := p.plc(it.PLC); c != nil {
			name = c.Name
		}
		r.names = append(r.names, EvItem{it.Part, name, it.Dev, it.Name, it.item().Type})
	}
}

// flush 把還沒錄完的紀錄存檔。
func (r *Recorder) flush() {
	for _, c := range r.open {
		c.ev.Done = true
		r.save(c.ev)
	}
	r.open = nil
}

// tick 由引擎定時呼叫；read 回傳各擷取項目目前的值。
func (r *Recorder) tick(now time.Time, read func([]RecItem) []string) {
	if len(r.items) == 0 || now.Before(r.next) {
		return
	}
	step := time.Duration(r.cfg.Interval) * time.Millisecond
	r.next = r.next.Add(step)
	if now.Sub(r.next) >= 0 {
		r.next = now.Add(step)
	}
	s := sample{now, read(r.items)}
	r.ring = append(r.ring, s)
	keep := time.Duration(r.cfg.Before)*time.Second + step
	i := 0
	for i < len(r.ring)-1 && now.Sub(r.ring[i].at) > keep {
		i++
	}
	r.ring = r.ring[i:]
	open := r.open[:0]
	for _, c := range r.open {
		c.ev.add(int(now.Sub(c.at).Milliseconds()), s.v, c.last)
		if now.Sub(c.at) >= time.Duration(c.ev.After)*time.Second {
			c.ev.Done = true
			r.save(c.ev)
		} else {
			open = append(open, c)
		}
	}
	r.open = open
}

// trigger 異常出現：values 是異常這一刻的值。回傳紀錄編號（沒有擷取項目時為空字串）。
func (r *Recorder) trigger(a Alarm, plc string, now time.Time, values []string) string {
	if len(r.items) == 0 {
		return ""
	}
	ev := &Event{EvInfo: EvInfo{ID: newID(), Alarm: a.ID, PLC: plc, Dev: a.Dev, Name: a.Name, At: now.UnixMilli(),
		Before: r.cfg.Before, After: r.cfg.After, Interval: r.cfg.Interval},
		App: appID, Items: r.names, T: []int{}, C: make([][][2]any, len(r.items))}
	for i := range ev.C {
		ev.C[i] = [][2]any{}
	}
	last := make([]string, len(r.items))
	window := time.Duration(r.cfg.Before) * time.Second
	for _, s := range r.ring {
		if d := now.Sub(s.at); d > 0 && d < window+time.Duration(r.cfg.Interval)*time.Millisecond {
			ev.add(-int(d.Milliseconds()), s.v, last)
		}
	}
	ev.add(0, values, last)
	c := &capture{ev, now, last}
	if r.cfg.After == 0 {
		ev.Done = true
	} else {
		if len(r.open) >= 10 { // 異常連續跳很多個時，最舊的先收尾
			r.open[0].ev.Done = true
			r.save(r.open[0].ev)
			r.open = r.open[1:]
		}
		r.open = append(r.open, c)
	}
	r.save(ev) // 先存一次，就算馬上斷電也留得住異常前的資料
	r.prune()
	return ev.ID
}

func (r *Recorder) prune() {
	list := r.list()
	var total int64
	for i, e := range list { // 新到舊
		if st, err := os.Stat(r.path(e.ID)); err == nil {
			total += st.Size()
		}
		if i >= maxEvents || (i > 0 && total > maxEventByte) {
			r.remove(e.ID)
		}
	}
}

// memory 回傳還在記憶體裡的紀錄（錄製中或尚未寫入）；沒有就回傳檔案路徑。
func (r *Recorder) memory(id string) (*Event, string, error) {
	if !evID.MatchString(id) {
		return nil, "", fmt.Errorf("紀錄編號不正確")
	}
	for _, c := range r.open {
		if c.ev.ID == id {
			return c.ev.snapshot(), "", nil
		}
	}
	path := r.path(id)
	return disk.get(path), path, nil
}

func readEvent(path string) (*Event, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("找不到這筆紀錄（可能已被刪除）")
	}
	ev := &Event{}
	if err := json.Unmarshal(b, ev); err != nil {
		return nil, fmt.Errorf("紀錄檔損壞")
	}
	return ev, nil
}

// list 依發生時間新到舊。
func (r *Recorder) list() []EvInfo {
	if r.infos == nil {
		r.infos = map[string]EvInfo{}
		files, _ := filepath.Glob(filepath.Join(r.dir, "*.json"))
		for _, f := range files {
			var i EvInfo
			b, err := os.ReadFile(f)
			if err != nil || json.Unmarshal(b, &i) != nil || !evID.MatchString(i.ID) {
				continue
			}
			r.infos[i.ID] = i
		}
		for _, c := range r.open {
			r.infos[c.ev.ID] = c.ev.EvInfo
		}
	}
	open := map[string]bool{}
	for _, c := range r.open {
		open[c.ev.ID] = true
	}
	out := []EvInfo{}
	for _, i := range r.infos {
		if !open[i.ID] {
			i.Done = true // 程式中途結束的紀錄不會再增加
		}
		out = append(out, i)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].At > out[b].At })
	return out
}

func (r *Recorder) remove(id string) error {
	if !evID.MatchString(id) {
		return fmt.Errorf("紀錄編號不正確")
	}
	open := r.open[:0]
	for _, c := range r.open {
		if c.ev.ID != id {
			open = append(open, c)
		}
	}
	r.open = open
	delete(r.infos, id)
	if err := disk.drop(r.path(id)); err != nil {
		return fmt.Errorf("找不到這筆紀錄（可能已被刪除）")
	}
	return nil
}

func (r *Recorder) importEvent(ev *Event) error {
	bad := fmt.Errorf("這不是本系統匯出的異常記錄檔")
	if ev.App != appID || len(ev.Items) == 0 || len(ev.Items) > maxRecItems || len(ev.C) != len(ev.Items) || len(ev.T) == 0 || len(ev.T) > 20000 {
		return bad
	}
	for _, c := range ev.C {
		for _, p := range c {
			n, ok := p[0].(float64)
			if _, s := p[1].(string); !ok || !s || n < 0 || int(n) >= len(ev.T) {
				return bad
			}
		}
	}
	if !evID.MatchString(ev.ID) || r.exists(ev.ID) {
		ev.ID = newID()
	}
	ev.Done = true
	r.save(ev)
	r.prune()
	return nil
}

func (r *Recorder) exists(id string) bool {
	if disk.get(r.path(id)) != nil {
		return true
	}
	_, err := os.Stat(r.path(id))
	return err == nil
}

// table 展開成表格（匯出 CSV 用）。
func (ev *Event) table() [][]string {
	head := []string{"相對秒數", "時間"}
	for _, it := range ev.Items {
		head = append(head, it.Part+" "+it.Name+"（"+it.PLC+" "+it.Dev+"）")
	}
	out := [][]string{head}
	cur := make([]string, len(ev.Items))
	pos := make([]int, len(ev.Items))
	for n, ms := range ev.T {
		row := []string{fmt.Sprintf("%.1f", float64(ms)/1000), time.UnixMilli(ev.At + int64(ms)).Format("2006/01/02 15:04:05.000")}
		for i := range ev.Items {
			for pos[i] < len(ev.C[i]) && toInt(ev.C[i][pos[i]][0]) <= n {
				cur[i], _ = ev.C[i][pos[i]][1].(string)
				pos[i]++
			}
			v := cur[i]
			if ev.Items[i].Type == "bit" {
				v = map[string]string{"1": "ON", "0": "OFF"}[v]
			}
			row = append(row, v)
		}
		out = append(out, row)
	}
	return out
}

func toInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case float64:
		return int(n)
	}
	return 0
}
