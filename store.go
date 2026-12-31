package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type PLC struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Model  string `json:"model"` // "FX5" or "iQ-R"
	IP     string `json:"ip"`
	Port   int    `json:"port"`
	Proto  string `json:"proto"` // tcp or udp
	Remote Remote `json:"remote"`
}
type Point struct {
	ID   string `json:"id"`
	PLC  string `json:"plc"`
	Dev  string `json:"dev"`
	Name string `json:"name"`
}
type IOPage struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Points []Point `json:"points"`
}
type Row struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	PLC    string `json:"plc"`
	Plus   string `json:"plus"`
	Minus  string `json:"minus"`
	Dev    string `json:"dev"`
	Type   string `json:"type"`
	Format string `json:"format"`
}
type ManPage struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Rows []Row  `json:"rows"`
}
type Alarm struct {
	ID   string `json:"id"`
	Seq  int    `json:"seq"`
	PLC  string `json:"plc"`
	Dev  string `json:"dev"`
	Name string `json:"name"`
}
type Reset struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	PLC  string `json:"plc"`
	Dev  string `json:"dev"`
}
type NameEnt struct {
	Seq    int    `json:"seq"`
	PLC    string `json:"plc"`
	Dev    string `json:"dev"`
	Name   string `json:"name"`
	Format string `json:"format"`
	Type   string `json:"type"`
	Part   string `json:"part,omitempty"`
	Plus   string `json:"plus"`
	Minus  string `json:"minus"`
}
type Project struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Rev     int       `json:"rev"`
	PLCs    []PLC     `json:"plcs"`
	IOPages []IOPage  `json:"ioPages"`
	Manual  []ManPage `json:"manual"`
	Alarms  []Alarm   `json:"alarms"`
	Resets  []Reset   `json:"resets"`
	Names   []NameEnt `json:"names"`
	Rec     []RecItem `json:"rec"`
	RecCfg  RecCfg    `json:"recCfg"`
}
type DB struct {
	Active   string     `json:"active"`
	Projects []*Project `json:"projects"`
}

func newID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (p *Project) fill() {
	if p.PLCs == nil {
		p.PLCs = []PLC{}
	}
	if p.IOPages == nil {
		p.IOPages = []IOPage{}
	}
	for i := range p.IOPages {
		if p.IOPages[i].Points == nil {
			p.IOPages[i].Points = []Point{}
		}
	}
	if p.Manual == nil {
		p.Manual = []ManPage{}
	}
	for i := range p.Manual {
		if p.Manual[i].Rows == nil {
			p.Manual[i].Rows = []Row{}
		}
	}
	if p.Alarms == nil {
		p.Alarms = []Alarm{}
	}
	if p.Resets == nil {
		p.Resets = []Reset{}
	}
	if p.Rec == nil {
		p.Rec = []RecItem{}
	}
	p.RecCfg.fill()
	if p.Names == nil {
		p.Names = []NameEnt{}
	}
}

func (p *Project) plc(id string) *PLC {
	for i := range p.PLCs {
		if p.PLCs[i].ID == id {
			return &p.PLCs[i]
		}
	}
	return nil
}

func (p *Project) validate() error {
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("專案名稱不能空白")
	}
	names := map[string]bool{}
	for _, c := range p.PLCs {
		if strings.TrimSpace(c.Name) == "" || names[c.Name] {
			return fmt.Errorf("PLC 名稱不能空白或重複")
		}
		names[c.Name] = true
		if c.Model != "FX5" && c.Model != "iQ-R" {
			return fmt.Errorf("機型只能是 FX5 或 iQ-R")
		}
		if c.IP == "" || strings.ContainsAny(c.IP, " /:") {
			return fmt.Errorf("%s：IP 不正確", c.Name)
		}
		if c.Port < 1 || c.Port > 65534 || (c.Model == "FX5" && c.Port >= 5549 && c.Port <= 5569) {
			return fmt.Errorf("%s：埠號不可用（1～65534，FX5 的 5549～5569 為系統使用）", c.Name)
		}
		if c.Proto != "tcp" && c.Proto != "udp" {
			return fmt.Errorf("通訊協定只能是 TCP 或 UDP")
		}
		for _, d := range []string{c.Remote.RX, c.Remote.RY} {
			if d != "" {
				n, _ := splitDev(d)
				if n == "RX" || n == "RY" {
					return fmt.Errorf("%s：RX/RY 對應不能填 RX/RY", c.Name)
				}
				if _, err := parseRef(d, c.Model, Remote{}); err != nil {
					return fmt.Errorf("%s：%w", c.Name, err)
				}
			}
		}
	}
	check := func(where, plc, dev string, needBit, needWord bool) error {
		c := p.plc(plc)
		if c == nil {
			return fmt.Errorf("%s：請選擇 PLC", where)
		}
		r, err := parseRef(dev, c.Model, c.Remote)
		if err != nil {
			return fmt.Errorf("%s：%w", where, err)
		}
		if needBit && !r.IsBit() {
			return fmt.Errorf("%s：「%s」是字元軟元件，請加位元，例如 %s.0", where, dev, dev)
		}
		if needWord && (r.Info().bit || r.Bit >= 0) {
			return fmt.Errorf("%s：「%s」不是數值用的字元軟元件", where, dev)
		}
		return nil
	}
	for _, g := range p.IOPages {
		for _, x := range g.Points {
			if err := check("IO「"+g.Name+"」", x.PLC, x.Dev, true, false); err != nil {
				return err
			}
		}
	}
	for _, g := range p.Manual {
		for _, x := range g.Rows {
			w := "手動「" + g.Name + " / " + x.Name + "」"
			for _, d := range []string{x.Plus, x.Minus} {
				if d != "" {
					if err := check(w, x.PLC, d, true, false); err != nil {
						return err
					}
				}
			}
			if x.Dev != "" {
				if err := check(w, x.PLC, x.Dev, false, true); err != nil {
					return err
				}
			}
		}
	}
	for _, a := range p.Alarms {
		if err := check(fmt.Sprintf("異常 %d", a.Seq), a.PLC, a.Dev, true, false); err != nil {
			return err
		}
	}
	if err := p.RecCfg.validate(); err != nil {
		return err
	}
	if len(p.Rec) > maxRecItems {
		return fmt.Errorf("擷取項目最多 %d 個", maxRecItems)
	}
	for _, x := range p.Rec {
		bit := x.item().Type == "bit"
		if err := check("擷取項目「"+x.Name+"」", x.PLC, x.Dev, bit, !bit); err != nil {
			return err
		}
	}
	for _, a := range p.Resets {
		if err := check("復歸「"+a.Name+"」", a.PLC, a.Dev, true, false); err != nil {
			return err
		}
	}
	return nil
}

type Store struct{ dir string }

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	f.Close()
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s Store) Load() (*DB, error) {
	os.MkdirAll(filepath.Join(s.dir, "備份"), 0o755)
	db := &DB{}
	b, err := os.ReadFile(filepath.Join(s.dir, "projects.json"))
	if os.IsNotExist(err) {
		p := &Project{ID: newID(), Name: "我的專案"}
		p.fill()
		db.Projects, db.Active = []*Project{p}, p.ID
		return db, s.Save(db)
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, db); err != nil || len(db.Projects) == 0 {
		return nil, fmt.Errorf("資料檔 projects.json 損壞，請從「備份」資料夾還原：%v", err)
	}
	for _, p := range db.Projects {
		p.fill()
	}
	// one backup per start, keep the newest 20
	writeFileAtomic(filepath.Join(s.dir, "備份", "projects-"+time.Now().Format("20060102-150405")+".json"), b)
	old, _ := filepath.Glob(filepath.Join(s.dir, "備份", "projects-*.json"))
	sort.Strings(old)
	for len(old) > 20 {
		os.Remove(old[0])
		old = old[1:]
	}
	return db, nil
}

func (s Store) Save(db *DB) error {
	b, err := json.MarshalIndent(db, "", " ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(s.dir, "projects.json"), b)
}
