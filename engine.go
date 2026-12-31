package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"
)

type Item struct {
	PLC    string `json:"plc"`
	Dev    string `json:"dev"`
	Type   string `json:"type"` // "bit" or numeric type
	Format string `json:"format"`
}

func (i Item) key() string { return i.PLC + "|" + i.Dev + "|" + i.Type + "|" + i.Format }

type Value struct {
	On  bool   `json:"on,omitempty"`
	V   string `json:"v,omitempty"`
	Err string `json:"err,omitempty"`
}

type PLCState struct {
	OK     bool   `json:"ok"`
	Err    string `json:"err,omitempty"`
	EverOK bool   `json:"everOk"`
}

type HistRec struct {
	Alarm string `json:"alarm"`
	Seq   int    `json:"seq"`
	PLC   string `json:"plc"`
	Dev   string `json:"dev"`
	Name  string `json:"name"`
	On    int64  `json:"on"`
	Off   int64  `json:"off"`
	Event string `json:"event,omitempty"`
}

type runner struct {
	cfg    PLC
	cl     *Client
	stop   chan struct{}
	done   chan struct{}
	holdMu sync.Mutex
}

type holdKey struct{ plc, dev string }

type Engine struct {
	mu      sync.Mutex
	dir     string
	proj    Project // snapshot of the active project
	run     map[string]*runner
	watch   map[string]watchEntry
	values  map[string]Value
	state   map[string]PLCState
	active  map[string]int64 // alarm id -> since (ms)
	history []HistRec
	holds   map[holdKey]map[string]time.Time
	dead    map[string]time.Time // released hold ids
	pending map[holdKey]bool     // OFF writes still owed to the PLC
	rec     Recorder
}

type watchEntry struct {
	item Item
	exp  time.Time
}

func NewEngine(dir string) *Engine {
	e := &Engine{dir: dir, run: map[string]*runner{}, watch: map[string]watchEntry{}, values: map[string]Value{},
		state: map[string]PLCState{}, active: map[string]int64{}, holds: map[holdKey]map[string]time.Time{},
		dead: map[string]time.Time{}, pending: map[holdKey]bool{}}
	go e.reaper()
	go e.sampler()
	return e
}

func (e *Engine) histPath(id string) string { return filepath.Join(e.dir, "history-"+id+".json") }

func (e *Engine) saveHistoryLocked() {
	b, _ := json.Marshal(e.history)
	writeFileAtomic(e.histPath(e.proj.ID), b)
}

// Apply switches the engine to (a new version of) a project.
func (e *Engine) Apply(p Project) {
	e.mu.Lock()
	switched := e.proj.ID != p.ID
	var stopping []*runner
	for id, r := range e.run {
		c := p.plc(id)
		if switched || c == nil || *c != r.cfg {
			stopping = append(stopping, r)
		}
	}
	e.mu.Unlock()
	// release held outputs before the connection goes away
	for _, r := range stopping {
		e.releaseAll(r.cfg.ID)
	}
	e.mu.Lock()
	for _, r := range stopping {
		close(r.stop)
		delete(e.run, r.cfg.ID)
		delete(e.state, r.cfg.ID)
	}
	e.mu.Unlock()
	for _, r := range stopping {
		<-r.done
		r.cl.Close()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if switched {
		e.values, e.watch, e.active = map[string]Value{}, map[string]watchEntry{}, map[string]int64{}
		e.pending = map[holdKey]bool{}
		e.history = []HistRec{}
		if b, err := os.ReadFile(e.histPath(p.ID)); err == nil {
			json.Unmarshal(b, &e.history)
		}
		// records left open by a previous run stay open until re-read
		for _, h := range e.history {
			if h.Off == 0 {
				e.active[h.Alarm] = h.On
			}
		}
	}
	e.proj = p
	p.RecCfg.fill()
	e.rec.configure(filepath.Join(e.dir, "異常記錄", p.ID), p)
	keep := map[string]bool{}
	for _, a := range p.Alarms {
		keep[a.ID] = true
	}
	for id := range e.active {
		if !keep[id] {
			delete(e.active, id)
			e.closeHistLocked(id)
		}
	}
	for _, c := range p.PLCs {
		if e.run[c.ID] != nil {
			continue
		}
		r := &runner{cfg: c, cl: &Client{Proto: c.Proto, Addr: net.JoinHostPort(c.IP, strconv.Itoa(c.Port))},
			stop: make(chan struct{}), done: make(chan struct{})}
		e.run[c.ID] = r
		e.state[c.ID] = PLCState{Err: "連線中"}
		go e.loop(r)
	}
}

func (e *Engine) closeHistLocked(alarm string) {
	for i := len(e.history) - 1; i >= 0; i-- {
		if e.history[i].Alarm == alarm && e.history[i].Off == 0 {
			e.history[i].Off = time.Now().UnixMilli()
			e.saveHistoryLocked()
			return
		}
	}
}

type job struct {
	item  Item
	ref   Ref
	words int // 0 = bit read
}

func (e *Engine) loop(r *runner) {
	defer close(r.done)
	for {
		wait := 120 * time.Millisecond
		if !e.cycle(r) {
			wait = time.Second
		}
		select {
		case <-r.stop:
			return
		case <-time.After(wait):
		}
	}
}

func friendly(err error) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "連線逾時（檢查 IP、埠號、網路線與 PLC 電源）"
	}
	var ec EndCodeError
	if errors.As(err, &ec) {
		return ec.Error()
	}
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Op == "dial" {
		return "無法連線（檢查 IP、埠號與 PLC 的 SLMP 連接設定）"
	}
	return "PLC 端關閉了連線或網路中斷（檢查網路線與 PLC 電源）"
}

// cycle reads everything that is needed from one PLC. false = not connected.
func (e *Engine) cycle(r *runner) bool {
	id := r.cfg.ID
	now := time.Now()
	items := map[string]Item{}
	e.mu.Lock()
	for k, w := range e.watch {
		if now.After(w.exp) {
			delete(e.watch, k)
			delete(e.values, k)
		} else if w.item.PLC == id {
			items[k] = w.item
		}
	}
	var alarms []Alarm
	for _, a := range e.proj.Alarms {
		if a.PLC == id {
			alarms = append(alarms, a)
			it := Item{id, a.Dev, "bit", ""}
			items[it.key()] = it
		}
	}
	for _, x := range e.proj.Rec {
		if x.PLC == id {
			it := x.item()
			items[it.key()] = it
		}
	}
	e.mu.Unlock()

	result := map[string]Value{}
	groups := map[string][]job{}
	for k, it := range items {
		ref, err := parseRef(it.Dev, r.cfg.Model, r.cfg.Remote)
		if err != nil {
			result[k] = Value{Err: err.Error()}
			continue
		}
		j := job{item: it, ref: ref}
		switch {
		case it.Type == "bit" && ref.Info().bit:
		case it.Type == "bit" && ref.Bit >= 0:
			j.words = 1
		case it.Type != "bit" && !ref.Info().bit && ref.Bit < 0:
			j.words = words(it.Type)
		default:
			result[k] = Value{Err: "軟元件與型態不符"}
			continue
		}
		g := ref.Name + "/b"
		if j.words > 0 {
			g = ref.Name + "/w"
		}
		groups[g] = append(groups[g], j)
	}

	var fatal error
	// always probe, so the connection state is real even with nothing to watch
	if len(groups) == 0 {
		if _, err := r.cl.ReadBits(0x91, 400, 1); err != nil {
			var ec EndCodeError
			if !errors.As(err, &ec) {
				fatal = err
			}
		}
	}
	for _, js := range groups {
		if fatal != nil {
			break
		}
		sort.Slice(js, func(a, b int) bool { return js[a].ref.Num < js[b].ref.Num })
		bits := js[0].words == 0
		gap, limit := 16, maxWordPoints
		if bits {
			gap, limit = 64, maxBitPoints
		}
		size := func(j job) int { return max(j.words, 1) }
		for i := 0; i < len(js) && fatal == nil; {
			start := js[i].ref.Num
			end := start + size(js[i])
			n := i + 1
			for n < len(js) && js[n].ref.Num-end <= gap && js[n].ref.Num+size(js[n])-start <= limit {
				end = max(end, js[n].ref.Num+size(js[n]))
				n++
			}
			fatal = readBlock(r.cl, js[i:n], start, end-start, result)
			i = n
		}
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.run[id] != r {
		return false
	}
	st := e.state[id]
	if fatal != nil {
		e.state[id] = PLCState{false, friendly(fatal), st.EverOK}
		for k, w := range e.watch {
			if w.item.PLC == id {
				delete(e.values, k)
			}
		}
		for _, x := range e.proj.Rec {
			if x.PLC == id {
				delete(e.values, x.item().key())
			}
		}
		return false
	}
	e.state[id] = PLCState{OK: true, EverOK: true}
	for k, v := range result {
		e.values[k] = v
	}
	changed := false
	for _, a := range alarms {
		v, ok := result[Item{id, a.Dev, "bit", ""}.key()]
		if !ok || v.Err != "" {
			continue
		}
		_, was := e.active[a.ID]
		if v.On && !was {
			t := time.Now().UnixMilli()
			e.active[a.ID] = t
			now := time.Now()
			ev := e.rec.trigger(a, r.cfg.Name, now, e.recValuesLocked(e.rec.items))
			e.history = append(e.history, HistRec{a.ID, a.Seq, r.cfg.Name, a.Dev, a.Name, t, 0, ev})
			if len(e.history) > 5000 {
				e.history = e.history[len(e.history)-5000:]
			}
			changed = true
		} else if !v.On && was {
			delete(e.active, a.ID)
			e.closeHistLocked(a.ID)
		}
	}
	if changed {
		e.saveHistoryLocked()
	}
	if len(e.pending) > 0 {
		for k := range e.pending {
			if k.plc == id {
				go e.retryOff(r, k)
			}
		}
	}
	return true
}

// readBlock reads one merged range; on a PLC error code it retries point by point.
func readBlock(cl *Client, js []job, start, n int, out map[string]Value) error {
	code := js[0].ref.Info().code
	var bits []bool
	var ws []uint16
	var err error
	if js[0].words == 0 {
		bits, err = cl.ReadBits(code, start, n)
	} else {
		ws, err = cl.ReadWords(code, start, n)
	}
	if err != nil {
		var ec EndCodeError
		if !errors.As(err, &ec) {
			return err
		}
		if len(js) == 1 {
			out[js[0].item.key()] = Value{Err: ec.Error() + "（軟元件超出 PLC 範圍？）"}
			return nil
		}
		for i := range js {
			if err := readBlock(cl, js[i:i+1], js[i].ref.Num, max(js[i].words, 1), out); err != nil {
				return err
			}
		}
		return nil
	}
	for _, j := range js {
		o := j.ref.Num - start
		var v Value
		switch {
		case j.words == 0:
			v.On = bits[o]
		case j.item.Type == "bit":
			v.On = ws[o]&(1<<j.ref.Bit) != 0
		default:
			v.V = decodeValue(ws[o:o+j.words], j.item.Type, j.item.Format)
		}
		out[j.item.key()] = v
	}
	return nil
}

func (e *Engine) target(plc, dev string) (*runner, Ref, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.run[plc]
	if r == nil {
		return nil, Ref{}, fmt.Errorf("找不到 PLC")
	}
	ref, err := parseRef(dev, r.cfg.Model, r.cfg.Remote)
	if err != nil {
		return nil, ref, err
	}
	if !e.state[plc].OK {
		return nil, ref, fmt.Errorf("%s 未連線，無法寫入", r.cfg.Name)
	}
	return r, ref, nil
}

func writeBit(r *runner, ref Ref, v bool) error {
	if ref.Info().bit {
		return r.cl.WriteBit(ref.Info().code, ref.Num, v)
	}
	if ref.Bit < 0 {
		return fmt.Errorf("字元軟元件請指定 .0～.F")
	}
	return r.cl.WriteWordBit(ref.Info().code, ref.Num, ref.Bit, v)
}

func (e *Engine) Toggle(plc, dev string) error {
	r, ref, err := e.target(plc, dev)
	if err != nil {
		return err
	}
	var cur bool
	if ref.Info().bit {
		v, err := r.cl.ReadBits(ref.Info().code, ref.Num, 1)
		if err != nil {
			return errors.New(friendly(err))
		}
		cur = v[0]
	} else if ref.Bit >= 0 {
		w, err := r.cl.ReadWords(ref.Info().code, ref.Num, 1)
		if err != nil {
			return errors.New(friendly(err))
		}
		cur = w[0]&(1<<ref.Bit) != 0
	}
	if err := writeBit(r, ref, !cur); err != nil {
		return errors.New(friendly(err))
	}
	return nil
}

func (e *Engine) WriteValue(plc, dev, typ, format, val string) error {
	r, ref, err := e.target(plc, dev)
	if err != nil {
		return err
	}
	if ref.Info().bit || ref.Bit >= 0 {
		return fmt.Errorf("不是數值軟元件")
	}
	w, err := encodeValue(val, typ, format)
	if err != nil {
		return err
	}
	if err := r.cl.WriteWords(ref.Info().code, ref.Num, w); err != nil {
		return errors.New(friendly(err))
	}
	return nil
}

const holdTTL = 1500 * time.Millisecond

// Down turns a momentary button on; it stays on only while Beat keeps arriving.
func (e *Engine) Down(plc, dev, hid string) error {
	r, ref, err := e.target(plc, dev)
	if err != nil {
		return err
	}
	r.holdMu.Lock()
	defer r.holdMu.Unlock()
	k := holdKey{plc, dev}
	e.mu.Lock()
	if _, gone := e.dead[hid]; gone {
		e.mu.Unlock()
		return nil
	}
	if e.holds[k] == nil {
		e.holds[k] = map[string]time.Time{}
	}
	e.holds[k][hid] = time.Now().Add(holdTTL)
	delete(e.pending, k)
	e.mu.Unlock()
	if err := writeBit(r, ref, true); err != nil {
		e.mu.Lock()
		delete(e.holds, k)
		e.pending[k] = true // the write may have reached the PLC
		e.mu.Unlock()
		return errors.New(friendly(err))
	}
	return nil
}

func (e *Engine) Up(hid string) {
	e.mu.Lock()
	e.dead[hid] = time.Now()
	var off []holdKey
	for k, m := range e.holds {
		if _, ok := m[hid]; ok {
			delete(m, hid)
			if len(m) == 0 {
				delete(e.holds, k)
				off = append(off, k)
			}
		}
	}
	e.mu.Unlock()
	for _, k := range off {
		e.writeOff(k)
	}
}

func (e *Engine) writeOff(k holdKey) {
	e.mu.Lock()
	r := e.run[k.plc]
	if r == nil {
		e.mu.Unlock()
		return
	}
	e.pending[k] = true
	e.mu.Unlock()
	e.retryOff(r, k)
}

func (e *Engine) retryOff(r *runner, k holdKey) {
	r.holdMu.Lock()
	defer r.holdMu.Unlock()
	e.mu.Lock()
	owed, held := e.pending[k], len(e.holds[k]) > 0
	e.mu.Unlock()
	if !owed || held {
		return
	}
	ref, err := parseRef(k.dev, r.cfg.Model, r.cfg.Remote)
	if err == nil {
		err = writeBit(r, ref, false)
	}
	var ec EndCodeError
	if err == nil || errors.As(err, &ec) {
		e.mu.Lock()
		delete(e.pending, k)
		e.mu.Unlock()
	}
}

func (e *Engine) releaseAll(plc string) {
	e.mu.Lock()
	var off []holdKey
	for k, m := range e.holds {
		if plc == "" || k.plc == plc {
			for h := range m {
				e.dead[h] = time.Now()
			}
			delete(e.holds, k)
			off = append(off, k)
		}
	}
	e.mu.Unlock()
	for _, k := range off {
		e.writeOff(k)
	}
}

func (e *Engine) reaper() {
	for range time.Tick(100 * time.Millisecond) {
		now := time.Now()
		e.mu.Lock()
		var expired []string
		for _, m := range e.holds {
			for h, exp := range m {
				if now.After(exp) {
					expired = append(expired, h)
				}
			}
		}
		for h, t := range e.dead {
			if now.Sub(t) > time.Minute {
				delete(e.dead, h)
			}
		}
		e.mu.Unlock()
		for _, h := range expired {
			e.Up(h)
		}
	}
}

// Poll registers what a browser is looking at, keeps its holds alive and returns current data.
func (e *Engine) Poll(items []Item, holds []string) map[string]any {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	values := map[string]Value{}
	for _, it := range items {
		k := it.key()
		e.watch[k] = watchEntry{it, now.Add(3 * time.Second)}
		if v, ok := e.values[k]; ok && e.state[it.PLC].OK {
			values[k] = v
		}
	}
	for _, m := range e.holds {
		for _, h := range holds {
			if _, ok := m[h]; ok {
				m[h] = now.Add(holdTTL)
			}
		}
	}
	states := map[string]PLCState{}
	for k, v := range e.state {
		states[k] = v
	}
	active := map[string]int64{}
	for _, a := range e.proj.Alarms {
		if t, ok := e.active[a.ID]; ok && e.state[a.PLC].OK {
			active[a.ID] = t
		}
	}
	return map[string]any{"values": values, "plcs": states, "alarms": active}
}

func (e *Engine) History() []HistRec {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]HistRec{}, e.history...)
}

func (e *Engine) ClearHistory() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.history = []HistRec{}
	e.saveHistoryLocked()
}

// Shutdown releases every held button before the program ends.
func (e *Engine) Shutdown() {
	e.releaseAll("")
	e.mu.Lock()
	e.rec.flush()
	e.mu.Unlock()
	disk.wait()
}

func (e *Engine) recValuesLocked(items []RecItem) []string {
	out := make([]string, len(items))
	for i, x := range items {
		it := x.item()
		v, ok := e.values[it.key()]
		switch {
		case !ok || v.Err != "" || !e.state[x.PLC].OK:
		case it.Type != "bit":
			out[i] = v.V
		case v.On:
			out[i] = "1"
		default:
			out[i] = "0"
		}
	}
	return out
}

func (e *Engine) sampler() {
	for now := range time.Tick(50 * time.Millisecond) {
		e.mu.Lock()
		e.rec.tick(now, e.recValuesLocked)
		e.mu.Unlock()
	}
}

// Events runs fn with the recorder locked.
func (e *Engine) Events(fn func(r *Recorder)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	fn(&e.rec)
}
