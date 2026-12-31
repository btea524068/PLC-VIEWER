package main

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
)

type xText struct {
	T string `xml:"t"`
	R []struct {
		T string `xml:"t"`
	} `xml:"r"`
}

func (x xText) String() string {
	s := x.T
	for _, r := range x.R {
		s += r.T
	}
	return s
}

// readXlsx returns the first worksheet as rows of strings.
func readXlsx(data []byte) ([][]string, error) {
	bad := fmt.Errorf("Excel 檔打不開，請確認是 .xlsx")
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, bad
	}
	files := map[string]*zip.File{}
	for _, f := range z.File {
		files[f.Name] = f
	}
	load := func(name string, v any) error {
		f := files[name]
		if f == nil {
			return bad
		}
		r, err := f.Open()
		if err != nil {
			return bad
		}
		defer r.Close()
		b, err := io.ReadAll(io.LimitReader(r, 40<<20))
		if err != nil {
			return bad
		}
		return xml.Unmarshal(b, v)
	}
	var wb struct {
		Sheets []struct {
			RID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	var rels struct {
		R []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if load("xl/workbook.xml", &wb) != nil || load("xl/_rels/workbook.xml.rels", &rels) != nil || len(wb.Sheets) == 0 {
		return nil, bad
	}
	sheet := ""
	for _, r := range rels.R {
		if r.ID == wb.Sheets[0].RID {
			if strings.HasPrefix(r.Target, "/") {
				sheet = r.Target[1:]
			} else {
				sheet = path.Join("xl", r.Target)
			}
		}
	}
	var sst struct {
		SI []xText `xml:"si"`
	}
	if files["xl/sharedStrings.xml"] != nil {
		if load("xl/sharedStrings.xml", &sst) != nil {
			return nil, bad
		}
	}
	var ws struct {
		Rows []struct {
			N     int `xml:"r,attr"`
			Cells []struct {
				R  string `xml:"r,attr"`
				T  string `xml:"t,attr"`
				V  string `xml:"v"`
				IS xText  `xml:"is"`
			} `xml:"c"`
		} `xml:"sheetData>row"`
	}
	if load(sheet, &ws) != nil {
		return nil, bad
	}
	var out [][]string
	for _, row := range ws.Rows {
		for row.N > len(out)+1 && len(out) < 100000 {
			out = append(out, nil)
		}
		var line []string
		for _, c := range row.Cells {
			col := 0
			for _, ch := range c.R {
				if ch < 'A' || ch > 'Z' {
					break
				}
				col = col*26 + int(ch-'A') + 1
			}
			if col == 0 {
				col = len(line) + 1
			}
			if col > 200 {
				continue
			}
			for len(line) < col {
				line = append(line, "")
			}
			v := c.V
			switch c.T {
			case "s":
				if i, err := strconv.Atoi(v); err == nil && i >= 0 && i < len(sst.SI) {
					v = sst.SI[i].String()
				}
			case "inlineStr":
				v = c.IS.String()
			case "", "n":
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					v = strconv.FormatFloat(f, 'f', -1, 64)
				}
			}
			line[col-1] = v
		}
		out = append(out, line)
	}
	return out, nil
}

var typeNames = map[string]string{"bit": "位", "i16": "有符號16位", "u16": "無符號16位", "i32": "有符號32位", "u32": "無符號32位", "f32": "單精度實數", "f64": "雙精度實數"}

func writeXlsx(w io.Writer, rows []NameEnt) error {
	const head = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`
	var sh strings.Builder
	sh.WriteString(head + `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><cols><col min="1" max="2" width="12" customWidth="1" style="1"/><col min="3" max="9" width="18" customWidth="1" style="1"/></cols><sheetData>`)
	line := func(n int, v []string) {
		fmt.Fprintf(&sh, `<row r="%d">`, n)
		for i, s := range v {
			fmt.Fprintf(&sh, `<c r="%c%d" t="inlineStr" s="1"><is><t>`, 'A'+i, n)
			xml.EscapeText(&sh, []byte(s))
			sh.WriteString(`</t></is></c>`)
		}
		sh.WriteString(`</row>`)
	}
	line(1, headers)
	for i, r := range rows {
		line(i+2, []string{strconv.Itoa(r.Seq), r.PLC, r.Dev, r.Name, r.Format, typeNames[r.Type], r.Plus, r.Minus, r.Part})
	}
	sh.WriteString(`</sheetData></worksheet>`)
	const ct = "application/vnd.openxmlformats-officedocument.spreadsheetml."
	const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	z := zip.NewWriter(w)
	for _, f := range [][2]string{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="` + ct + `sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="` + ct + `worksheet+xml"/><Override PartName="/xl/styles.xml" ContentType="` + ct + `styles+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="` + rel + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="` + rel + `"><sheets><sheet name="清單" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="` + rel + `/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="` + rel + `/styles" Target="styles.xml"/></Relationships>`},
		{"xl/styles.xml", `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><fonts count="1"><font><sz val="11"/><name val="Calibri"/></font></fonts><fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills><borders count="1"><border/></borders><cellStyleXfs count="1"><xf/></cellStyleXfs><cellXfs count="2"><xf/><xf numFmtId="49" applyNumberFormat="1"/></cellXfs></styleSheet>`},
		{"xl/worksheets/sheet1.xml", sh.String()},
	} {
		x, err := z.Create(f[0])
		if err != nil {
			return err
		}
		body := f[1]
		if !strings.HasPrefix(body, "<?xml") {
			body = head + body
		}
		if _, err := io.WriteString(x, body); err != nil {
			return err
		}
	}
	return z.Close()
}
