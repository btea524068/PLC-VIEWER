package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

func words(typ string) int {
	switch typ {
	case "i32", "u32", "f32":
		return 2
	case "f64":
		return 4
	}
	return 1
}

// parseFormat "4.2" -> 4 integer digits, 2 decimals. ok=false when empty.
func parseFormat(f string) (int, int, bool) {
	f = strings.TrimSpace(f)
	if f == "" {
		return 0, 0, false
	}
	a, b, _ := strings.Cut(f, ".")
	i, err1 := strconv.Atoi(a)
	d := 0
	var err2 error
	if b != "" {
		d, err2 = strconv.Atoi(b)
	}
	if err1 != nil || err2 != nil || i < 1 || i > 15 || d < 0 || d > 8 {
		return 0, 0, false
	}
	return i, d, true
}

func isFloat(t string) bool { return t == "f32" || t == "f64" }

// decodeValue renders register words. Integer types with decimals are scaled (implied point, like GOT).
func decodeValue(w []uint16, typ, format string) string {
	_, dec, has := parseFormat(format)
	var u uint64
	for i := len(w) - 1; i >= 0; i-- {
		u = u<<16 | uint64(w[i])
	}
	if isFloat(typ) {
		var v float64
		bits := 64
		if typ == "f32" {
			v, bits = float64(math.Float32frombits(uint32(u))), 32
		} else {
			v = math.Float64frombits(u)
		}
		if has {
			return strconv.FormatFloat(v, 'f', dec, bits)
		}
		return strconv.FormatFloat(v, 'g', -1, bits)
	}
	var v int64
	switch typ {
	case "i16":
		v = int64(int16(u))
	case "i32":
		v = int64(int32(u))
	case "u32":
		v = int64(uint32(u))
	default:
		v = int64(uint16(u))
	}
	if !has || dec == 0 {
		return strconv.FormatInt(v, 10)
	}
	sign := ""
	if v < 0 {
		sign, v = "-", -v
	}
	p := int64(math.Pow10(dec))
	return fmt.Sprintf("%s%d.%0*d", sign, v/p, dec, v%p)
}

func encodeValue(s, typ, format string) ([]uint16, error) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, fmt.Errorf("「%s」不是數值", s)
	}
	intD, dec, has := parseFormat(format)
	if has && math.Abs(v) >= math.Pow10(intD) {
		return nil, fmt.Errorf("超出樣式 %s：整數最多 %d 位", format, intD)
	}
	if has {
		_, frac, _ := strings.Cut(strings.TrimSpace(s), ".")
		if len(strings.TrimRight(frac, "0")) > dec {
			return nil, fmt.Errorf("超出樣式 %s：小數最多 %d 位", format, dec)
		}
	}
	var u uint64
	switch typ {
	case "f32":
		if math.Abs(v) > math.MaxFloat32 {
			return nil, fmt.Errorf("超出單精度範圍")
		}
		u = uint64(math.Float32bits(float32(v)))
	case "f64":
		u = math.Float64bits(v)
	default:
		if has {
			v *= math.Pow10(dec)
		}
		r := math.Round(v)
		if math.Abs(r-v) > 1e-6 {
			return nil, fmt.Errorf("整數型態不能輸入小數")
		}
		lo, hi := 0.0, 65535.0
		switch typ {
		case "i16":
			lo, hi = -32768, 32767
		case "i32":
			lo, hi = -2147483648, 2147483647
		case "u32":
			hi = 4294967295
		}
		if r < lo || r > hi {
			return nil, fmt.Errorf("超出此型態可輸入範圍")
		}
		u = uint64(int64(r))
	}
	out := make([]uint16, words(typ))
	for i := range out {
		out[i] = uint16(u >> (16 * i))
	}
	return out, nil
}
