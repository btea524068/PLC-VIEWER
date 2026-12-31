package main

import (
	"encoding/hex"
	"testing"
)

func TestAddress(t *testing.T) {
	rm := Remote{RX: "X1000", RY: "D500"}
	for _, c := range []struct {
		dev, model string
		code       byte
		num, bit   int
	}{
		{"X20", "FX5", 0x9C, 16, -1}, {"X20", "iQ-R", 0x9C, 32, -1}, {"X100", "FX5", 0x9C, 64, -1}, {"Y37", "FX5", 0x9D, 31, -1},
		{"M100", "FX5", 0x90, 100, -1}, {"B1F", "iQ-R", 0xA0, 31, -1}, {"D0.F", "FX5", 0xA8, 0, 15}, {"W1F.A", "iQ-R", 0xB4, 31, 10},
		{"RX1F", "iQ-R", 0x9C, 0x101F, -1}, {"RY11", "iQ-R", 0xA8, 501, 1}, {"SD200", "iQ-R", 0xA9, 200, -1}, {"ZR10", "iQ-R", 0xB0, 10, -1},
	} {
		r, err := parseRef(c.dev, c.model, rm)
		if err != nil || r.Info().code != c.code || r.Num != c.num || r.Bit != c.bit {
			t.Errorf("%s %s => %+v %v", c.dev, c.model, r, err)
		}
	}
	for _, bad := range []string{"X8", "M1.0", "D1.G", "Q5", "D", "RX0"} {
		if _, err := parseRef(bad, "FX5", Remote{}); err == nil {
			t.Errorf("%s should fail", bad)
		}
	}
	got, _ := seq("X36", 4, "FX5", Remote{})
	if got[1] != "X37" || got[2] != "X40" {
		t.Error(got)
	}
	got, _ = seq("D0.E", 3, "FX5", Remote{})
	if got[2] != "D1.0" {
		t.Error(got)
	}
}

func TestValue(t *testing.T) {
	for _, c := range []struct{ typ, fmt, in, out string }{
		{"u16", "", "65535", "65535"}, {"i16", "4.1", "-12.5", "-12.5"}, {"i16", "3.2", "-0.05", "-0.05"}, {"i32", "", "-100000", "-100000"},
		{"u32", "4.2", "1234.56", "1234.56"}, {"f32", "4.2", "1234.56", "1234.56"}, {"f64", "", "3.14159265358979", "3.14159265358979"},
	} {
		w, err := encodeValue(c.in, c.typ, c.fmt)
		if err != nil || decodeValue(w, c.typ, c.fmt) != c.out || len(w) != words(c.typ) {
			t.Errorf("%+v %v %v", c, w, err)
		}
	}
	for _, c := range [][3]string{{"u16", "", "-1"}, {"u16", "", "65536"}, {"i16", "", "1.5"}, {"f32", "4.2", "12345"}, {"f32", "4.2", "1.234"}, {"u16", "", "abc"}} {
		if _, err := encodeValue(c[2], c[0], c[1]); err == nil {
			t.Error("should fail", c)
		}
	}
}

func TestTypeNames(t *testing.T) {
	for in, want := range map[string]string{"位": "bit", "單經度實數": "f32", "單精度實數": "f32", "雙精度實數": "f64", "無符16位": "u16", "有符16": "i16", "有符號32位": "i32", "無符32位": "u32", "無符號 16 位": "u16"} {
		if got, ok := parseType(in); !ok || got != want {
			t.Error(in, got, ok)
		}
	}
}

func TestFrame(t *testing.T) {
	// 3E binary: batch read M100, 8 points in bit units
	got := hex.EncodeToString(buildFrame(0x0401, 1, devSpec(0x90, 100, 8)))
	if got != "500000ffff03000c0004000104010064000090"+"0800" {
		t.Error(got)
	}
}
