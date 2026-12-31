package main

import (
	"fmt"
	"strconv"
	"strings"
)

type devInfo struct {
	code byte
	bit  bool // bit device
	hex  bool
}

var devTable = map[string]devInfo{
	"X": {0x9C, true, true}, "Y": {0x9D, true, true}, "M": {0x90, true, false}, "L": {0x92, true, false},
	"F": {0x93, true, false}, "V": {0x94, true, false}, "B": {0xA0, true, true}, "S": {0x98, true, false},
	"SM": {0x91, true, false}, "SB": {0xA1, true, true}, "TS": {0xC1, true, false}, "CS": {0xC4, true, false},
	"STS": {0xC7, true, false},
	"D":   {0xA8, false, false}, "W": {0xB4, false, true}, "R": {0xAF, false, false}, "ZR": {0xB0, false, false},
	"SD": {0xA9, false, false}, "SW": {0xB5, false, true}, "TN": {0xC2, false, false}, "CN": {0xC5, false, false},
	"STN": {0xC8, false, false}, "Z": {0xCC, false, false},
}

// Ref is a parsed device address.
type Ref struct {
	Name string // device letters
	Num  int    // point number sent in the frame
	Bit  int    // bit of a word device, -1 if none
}

func (r Ref) Info() devInfo { return devTable[r.Name] }
func (r Ref) IsBit() bool   { return r.Bit >= 0 || devTable[r.Name].bit }

func isFX(model string) bool { return model == "FX5" }

func radix(name, model string) int {
	if (name == "X" || name == "Y") && isFX(model) {
		return 8
	}
	if devTable[name].hex {
		return 16
	}
	return 10
}

// Remote maps RX/RY onto CPU devices (link refresh destination).
type Remote struct {
	Type string `json:"type"`
	RX   string `json:"rx"`
	RY   string `json:"ry"`
}

func splitDev(s string) (string, string) {
	s = strings.ToUpper(strings.TrimSpace(s))
	for _, p := range []string{"STS", "STN", "RX", "RY", "SM", "SB", "SD", "SW", "TS", "TN", "CS", "CN", "ZR", "X", "Y", "M", "L", "F", "V", "B", "S", "D", "W", "R", "Z"} {
		if strings.HasPrefix(s, p) {
			return p, s[len(p):]
		}
	}
	return "", s
}

func parseRef(s, model string, rm Remote) (Ref, error) {
	bad := func(msg string) (Ref, error) { return Ref{}, fmt.Errorf("軟元件「%s」%s", s, msg) }
	name, rest := splitDev(s)
	if name == "" || rest == "" {
		return bad("格式不正確")
	}
	if name == "RX" || name == "RY" {
		base := rm.RX
		if name == "RY" {
			base = rm.RY
		}
		if base == "" {
			return bad("尚未在 PLC 設定裡指定 " + name + " 的對應起始軟元件")
		}
		n, err := strconv.ParseUint(rest, 16, 32)
		if err != nil || n > 0xFFFF {
			return bad("編號須為十六進位")
		}
		if bn, _ := splitDev(base); bn == "RX" || bn == "RY" {
			return bad("對應起始軟元件不能是 RX/RY")
		}
		b, err := parseRef(base, model, Remote{})
		if err != nil {
			return Ref{}, err
		}
		if devTable[b.Name].bit {
			b.Num += int(n)
		} else {
			start := 0
			if b.Bit >= 0 {
				start = b.Bit
			}
			t := start + int(n)
			b.Num += t / 16
			b.Bit = t % 16
		}
		return b, nil
	}
	info := devTable[name]
	bit := -1
	if i := strings.IndexByte(rest, '.'); i >= 0 {
		if info.bit {
			return bad("位元軟元件不能加 .位元")
		}
		b, err := strconv.ParseUint(rest[i+1:], 16, 8)
		if err != nil || len(rest[i+1:]) != 1 || b > 15 {
			return bad("位元須為 0～F")
		}
		bit, rest = int(b), rest[:i]
	}
	n, err := strconv.ParseUint(rest, radix(name, model), 32)
	if err != nil {
		return bad(fmt.Sprintf("編號須為 %d 進位", radix(name, model)))
	}
	if n > 0xFFFFFF {
		return bad("編號超出範圍")
	}
	return Ref{name, int(n), bit}, nil
}

func formatRef(r Ref, model string) string {
	s := r.Name + strings.ToUpper(strconv.FormatInt(int64(r.Num), radix(r.Name, model)))
	if r.Bit >= 0 {
		s += fmt.Sprintf(".%X", r.Bit)
	}
	return s
}

// seq returns count consecutive addresses starting at start.
func seq(start string, count int, model string, rm Remote) ([]string, error) {
	if count < 1 || count > 2000 {
		return nil, fmt.Errorf("點數須為 1～2000")
	}
	if _, err := parseRef(start, model, rm); err != nil {
		return nil, err
	}
	name, _ := splitDev(start)
	out := make([]string, 0, count)
	if name == "RX" || name == "RY" {
		_, rest := splitDev(start)
		n, _ := strconv.ParseUint(rest, 16, 32)
		for i := 0; i < count; i++ {
			out = append(out, fmt.Sprintf("%s%X", name, int(n)+i))
		}
		return out, nil
	}
	r, _ := parseRef(start, model, rm)
	for i := 0; i < count; i++ {
		out = append(out, formatRef(r, model))
		if r.Bit >= 0 {
			r.Bit++
			if r.Bit == 16 {
				r.Bit, r.Num = 0, r.Num+1
			}
		} else {
			r.Num++
		}
	}
	return out, nil
}
