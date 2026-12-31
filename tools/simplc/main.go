// simplc: a small SLMP (3E binary) PLC simulator used only for testing.
package main

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"sync"
)

var (
	mu     sync.Mutex
	bits   = map[byte]map[int]bool{}
	wrds   = map[byte]map[int]uint16{}
	forced = map[string]bool{} // "program controlled" bits: restored after every access
	frames []string
	writes []string
	ln     net.Listener
	uc     net.PacketConn
	conns  = map[net.Conn]bool{}
	port   string
)

var bitDev = map[byte]bool{0x9C: true, 0x9D: true, 0x90: true, 0x92: true, 0x93: true, 0x94: true, 0xA0: true, 0x98: true, 0x91: true, 0xA1: true, 0xC1: true, 0xC4: true, 0xC7: true}

func key(c byte, n int) string { return strconv.Itoa(int(c)) + ":" + strconv.Itoa(n) }
func getBit(c byte, n int) bool {
	if v, ok := forced[key(c, n)]; ok {
		return v
	}
	return bits[c][n]
}
func setBit(c byte, n int, v bool) {
	if bits[c] == nil {
		bits[c] = map[int]bool{}
	}
	bits[c][n] = v
}
func setWord(c byte, n int, v uint16) {
	if wrds[c] == nil {
		wrds[c] = map[int]uint16{}
	}
	wrds[c][n] = v
}

// handle returns the response frame for one request frame.
func handle(req []byte) []byte {
	mu.Lock()
	defer mu.Unlock()
	res := func(end uint16, data []byte) []byte {
		out := []byte{0xD0, 0, 0, 0xFF, 0xFF, 3, 0, 0, 0, byte(end), byte(end >> 8)}
		binary.LittleEndian.PutUint16(out[7:], uint16(2+len(data)))
		return append(out, data...)
	}
	if len(req) < 21 || req[0] != 0x50 || int(binary.LittleEndian.Uint16(req[7:]))+9 != len(req) {
		return res(0xC059, nil)
	}
	if len(frames) < 20000 {
		frames = append(frames, hex.EncodeToString(req))
	}
	cmd, sub := binary.LittleEndian.Uint16(req[11:]), binary.LittleEndian.Uint16(req[13:])
	num := int(req[15]) | int(req[16])<<8 | int(req[17])<<16
	code, n := req[18], int(binary.LittleEndian.Uint16(req[19:]))
	limit := 960
	if sub == 1 {
		limit = 3584
	}
	if n < 1 || n > limit {
		return res(0xC051, nil)
	}
	span := n
	if sub == 0 && bitDev[code] {
		span = n * 16
	}
	max := 65536
	if code == 0xA8 {
		max = 8000 // D range of an FX5U
	}
	if num+span > max {
		return res(0xC056, nil)
	}
	data := req[21:]
	switch {
	case cmd == 0x0401 && sub == 1:
		if !bitDev[code] {
			return res(0xC05B, nil)
		}
		out := make([]byte, (n+1)/2)
		for i := 0; i < n; i++ {
			if getBit(code, num+i) {
				if i%2 == 0 {
					out[i/2] |= 0x10
				} else {
					out[i/2] |= 1
				}
			}
		}
		return res(0, out)
	case cmd == 0x0401 && sub == 0:
		out := make([]byte, n*2)
		for i := 0; i < n; i++ {
			var w uint16
			if bitDev[code] {
				for b := 0; b < 16; b++ {
					if getBit(code, num+i*16+b) {
						w |= 1 << b
					}
				}
			} else {
				w = wrds[code][num+i]
			}
			binary.LittleEndian.PutUint16(out[i*2:], w)
		}
		return res(0, out)
	case cmd == 0x1401 && sub == 1:
		if len(data) != (n+1)/2 || !bitDev[code] {
			return res(0xC061, nil)
		}
		for i := 0; i < n; i++ {
			v := data[i/2]&0x10 != 0
			if i%2 == 1 {
				v = data[i/2]&1 != 0
			}
			setBit(code, num+i, v)
			writes = append(writes, "bit "+key(code, num+i)+" "+strconv.FormatBool(v))
		}
		return res(0, nil)
	case cmd == 0x1401 && sub == 0:
		if len(data) != n*2 || bitDev[code] {
			return res(0xC061, nil)
		}
		for i := 0; i < n; i++ {
			v := binary.LittleEndian.Uint16(data[i*2:])
			setWord(code, num+i, v)
			writes = append(writes, "word "+key(code, num+i)+" "+strconv.Itoa(int(v)))
		}
		return res(0, nil)
	}
	return res(0xC059, nil)
}

func serve(c net.Conn) {
	defer func() { mu.Lock(); delete(conns, c); mu.Unlock(); c.Close() }()
	for {
		head := make([]byte, 9)
		if _, err := io.ReadFull(c, head); err != nil {
			return
		}
		body := make([]byte, binary.LittleEndian.Uint16(head[7:]))
		if _, err := io.ReadFull(c, body); err != nil {
			return
		}
		if _, err := c.Write(handle(append(head, body...))); err != nil {
			return
		}
	}
}

func up() {
	mu.Lock()
	defer mu.Unlock()
	if ln != nil {
		return
	}
	l, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		log.Fatal(err)
	}
	u, err := net.ListenPacket("udp", "127.0.0.1:"+port)
	if err != nil {
		log.Fatal(err)
	}
	ln, uc = l, u
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns[c] = true
			mu.Unlock()
			go serve(c)
		}
	}()
	go func() {
		b := make([]byte, 9000)
		for {
			n, a, err := u.ReadFrom(b)
			if err != nil {
				return
			}
			u.WriteTo(handle(append([]byte{}, b[:n]...)), a)
		}
	}()
}

func down() {
	mu.Lock()
	defer mu.Unlock()
	if ln == nil {
		return
	}
	ln.Close()
	uc.Close()
	for c := range conns {
		c.Close()
	}
	ln = nil
}

func main() {
	flag.StringVar(&port, "port", "5010", "SLMP port")
	ctl := flag.String("ctl", "6010", "control port")
	flag.Parse()
	up()
	num := func(r *http.Request, k string) int { n, _ := strconv.Atoi(r.URL.Query().Get(k)); return n }
	h := func(path string, f func(r *http.Request) any) {
		http.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(f(r)) })
	}
	h("/bit", func(r *http.Request) any { // ?code=&num=[&v=0|1]
		mu.Lock()
		defer mu.Unlock()
		c, n := byte(num(r, "code")), num(r, "num")
		if v := r.URL.Query().Get("v"); v != "" {
			setBit(c, n, v == "1")
		}
		return getBit(c, n)
	})
	h("/word", func(r *http.Request) any {
		mu.Lock()
		defer mu.Unlock()
		c, n := byte(num(r, "code")), num(r, "num")
		if v := r.URL.Query().Get("v"); v != "" {
			setWord(c, n, uint16(num(r, "v")))
		}
		return wrds[c][n]
	})
	h("/force", func(r *http.Request) any { // PLC program overrides a bit
		mu.Lock()
		defer mu.Unlock()
		k := key(byte(num(r, "code")), num(r, "num"))
		if v := r.URL.Query().Get("v"); v == "" {
			delete(forced, k)
		} else {
			forced[k] = v == "1"
		}
		return true
	})
	h("/frames", func(r *http.Request) any { mu.Lock(); defer mu.Unlock(); return frames })
	h("/writes", func(r *http.Request) any {
		mu.Lock()
		defer mu.Unlock()
		out := append([]string{}, writes...)
		if r.URL.Query().Get("clear") != "" {
			writes = nil
		}
		return out
	})
	h("/clearframes", func(r *http.Request) any { mu.Lock(); defer mu.Unlock(); frames = nil; return true })
	h("/down", func(r *http.Request) any { down(); return true })
	h("/up", func(r *http.Request) any { up(); return true })
	log.Fatal(http.ListenAndServe("127.0.0.1:"+*ctl, nil))
}
