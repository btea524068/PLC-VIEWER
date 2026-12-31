package main

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
)

type ImportRow struct {
	NameEnt
	PLCID string `json:"plcId"`
	Line  int    `json:"line"`
	Err   string `json:"err"`
}

var headers = []string{"序", "PLC", "軟元件位址", "名稱", "樣式", "類型", "＋軟元件", "－軟元件", "部位"}

func headerIndex(h string) int {
	h = strings.ToUpper(strings.NewReplacer(" ", "", "　", "", "\ufeff", "").Replace(h))
	for i, list := range [][]string{
		{"序", "序號", "NO", "NO."}, {"PLC", "PLC名稱"}, {"軟元件位址", "軟元件地址", "軟元件", "位址", "地址"}, {"名稱", "註解", "內容"},
		{"樣式", "格式"}, {"類型", "型態", "型別"}, {"＋軟元件", "+軟元件", "+位址", "＋位址", "+"}, {"－軟元件", "-軟元件", "-位址", "－位址", "-"},
		{"部位", "部位名稱", "分區"},
	} {
		for _, a := range list {
			if h == a {
				return i
			}
		}
	}
	return -1
}

func parseType(s string) (string, bool) {
	s = strings.ToLower(strings.ReplaceAll(s, " ", ""))
	switch s {
	case "":
		return "", true
	case "位", "位元", "bit", "bool":
		return "bit", true
	case "i16", "u16", "i32", "u32", "f32", "f64":
		return s, true
	}
	has := func(a ...string) bool {
		for _, x := range a {
			if strings.Contains(s, x) {
				return true
			}
		}
		return false
	}
	switch {
	case has("雙", "double", "lreal"):
		return "f64", true
	case has("單", "实", "實", "浮點", "float", "real"):
		return "f32", true
	case has("16", "32"):
		p := "i"
		if has("無", "无", "unsigned", "uint") {
			p = "u"
		}
		if has("32") {
			return p + "32", true
		}
		return p + "16", true
	}
	return "", false
}

func readTable(name string, data []byte) ([][]string, error) {
	low := strings.ToLower(name)
	if strings.HasSuffix(low, ".xls") {
		return nil, fmt.Errorf("不支援舊版 .xls，請在 Excel 另存成 .xlsx")
	}
	if strings.HasSuffix(low, ".xlsx") || strings.HasSuffix(low, ".xlsm") {
		return readXlsx(data)
	}
	// text files arrive already decoded to UTF-8 by the browser
	text := strings.TrimPrefix(string(data), "\ufeff")
	first, _, _ := strings.Cut(text, "\n")
	r := csv.NewReader(strings.NewReader(text))
	if strings.Contains(first, "\t") {
		r.Comma = '\t'
	}
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	var out [][]string
	for {
		rec, err := r.Read()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("文字檔格式錯誤：%v", err)
		}
		out = append(out, rec)
	}
}

func parseImport(name string, data []byte, p *Project, defPLC string) ([]ImportRow, error) {
	t, err := readTable(name, data)
	if err != nil {
		return nil, err
	}
	var col []int
	start := -1
	for i, row := range t {
		m := []int{-1, -1, -1, -1, -1, -1, -1, -1, -1}
		for c, h := range row {
			if k := headerIndex(h); k >= 0 && m[k] < 0 {
				m[k] = c
			}
		}
		if m[3] >= 0 && (m[2] >= 0 || m[6] >= 0 || m[7] >= 0) {
			col, start = m, i+1
			break
		}
	}
	if start < 0 {
		return nil, fmt.Errorf("找不到標題列，至少需要「名稱」和「軟元件位址」（或 ＋／－軟元件）欄")
	}
	out := []ImportRow{}
	for i := start; i < len(t); i++ {
		get := func(k int) string {
			if col[k] >= 0 && col[k] < len(t[i]) {
				return strings.TrimSpace(t[i][col[k]])
			}
			return ""
		}
		if get(2)+get(3)+get(6)+get(7) == "" {
			continue
		}
		r := ImportRow{Line: i + 1}
		r.Seq, _ = strconv.Atoi(get(0))
		if r.Seq == 0 {
			r.Seq = len(out) + 1
		}
		r.PLC, r.Dev, r.Name, r.Format = get(1), strings.ToUpper(get(2)), get(3), get(4)
		r.Part = get(8)
		r.Plus, r.Minus = strings.ToUpper(get(6)), strings.ToUpper(get(7))
		var errs []string
		var c *PLC
		for j := range p.PLCs {
			if r.PLC == "" && p.PLCs[j].ID == defPLC || r.PLC != "" && strings.EqualFold(p.PLCs[j].Name, r.PLC) {
				c = &p.PLCs[j]
			}
		}
		typ, ok := parseType(get(5))
		if !ok {
			errs = append(errs, "類型「"+get(5)+"」看不懂")
		}
		if r.Format != "" {
			if _, _, ok := parseFormat(r.Format); !ok {
				errs = append(errs, "樣式「"+r.Format+"」格式不對（例 4.2）")
			}
		}
		if c == nil {
			errs = append(errs, "找不到 PLC「"+r.PLC+"」")
		} else {
			r.PLCID, r.PLC = c.ID, c.Name
			for n, d := range []string{r.Dev, r.Plus, r.Minus} {
				if d == "" {
					if n == 0 && r.Plus+r.Minus == "" {
						errs = append(errs, "沒有軟元件位址")
					}
					continue
				}
				ref, err := parseRef(d, c.Model, c.Remote)
				if err != nil {
					errs = append(errs, err.Error())
					continue
				}
				if n == 0 && typ == "" {
					if ref.IsBit() {
						typ = "bit"
					} else {
						typ = "u16"
					}
				}
				if n == 0 && (typ == "bit") != ref.IsBit() {
					errs = append(errs, "類型與軟元件 "+d+" 不符")
				}
				if n > 0 && !ref.IsBit() {
					errs = append(errs, d+" 不是位元")
				}
			}
		}
		r.Type, r.Err = typ, strings.Join(errs, "；")
		out = append(out, r)
	}
	return out, nil
}
