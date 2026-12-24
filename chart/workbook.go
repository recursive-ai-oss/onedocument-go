package chart

import (
	"bytes"
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/opc"
)

const (
	nsS        = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	relDocRoot = nsR + "/officeDocument"
	ctWorkbook = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"
	ctSheet    = "application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"
	ctStyles   = "application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"
)

// embeddedSheet is the name of the worksheet that holds the data of a chart
// made by marshalEmbedded.
const embeddedSheet = "Sheet1"

// marshalEmbedded writes a new chart for a document or a presentation: the
// chart part, and the workbook to be embedded beside it so that the data can
// be edited where the chart is shown. The values are laid out on the sheet
// embeddedSheet, the series in columns with their names in the first row,
// and the series refer to those cells.
//
// The part names the workbook by the relationship id rId1: relate it to the
// chart part with the package relationship type.
//
// It fails as [Marshal] does, and for a Spec with a reference, which has
// nothing to refer to.
func marshalEmbedded(s Spec, opts ...Option) (part, workbook []byte, err error) {
	w, err := newWriter(s, opts...)
	if err != nil {
		return nil, nil, err
	}
	if s.TitleRef != "" || s.Categories.Ref != "" {
		return nil, nil, errNoCells
	}
	for _, ser := range s.Series {
		if ser.NameRef != "" || ser.Values.Ref != "" || ser.Sizes.Ref != "" || ser.Categories.Ref != "" || ser.XValues.Ref != "" {
			return nil, nil, errNoCells
		}
	}
	t := &table{}
	w.series = slices.Clone(w.series)
	var shared string // the column of the shared categories
	for i := range w.series {
		ser := &w.series[i]
		cat := w.categories(i)
		own := pointsType(w.types[i]) && !ser.XValues.isZero() || !ser.Categories.isZero()
		switch {
		case cat.isZero():
		case own:
			cat.Ref = t.column("", cat)
		default:
			if shared == "" {
				shared = t.column("", cat)
			}
			cat.Ref = shared
		}
		ser.Categories, ser.XValues = cat, Values{}
		if pointsType(w.types[i]) {
			ser.Categories, ser.XValues = Values{}, cat
		}
		ser.Values.Ref = t.column(ser.Name, ser.Values)
		if ser.Name != "" {
			ser.NameRef = t.header(len(t.columns) - 1)
		}
		if w.types[i] == Bubble {
			ser.Sizes.Ref = t.column("", ser.Sizes)
		}
	}
	// The shared categories now stand with each series.
	w.s.Categories = Values{}
	if workbook, err = t.workbook(); err != nil {
		return nil, nil, err
	}
	return w.part(`<c:externalData r:id="rId1"><c:autoUpdate val="0"/></c:externalData>`), workbook, nil
}

var errNoCells = invalidSpec("a chart outside a workbook takes values, not references")

// table is the sheet of an embedded workbook, column by column.
type table struct {
	columns []struct {
		name   string
		values Values
	}
}

// column adds a column and returns the reference to its data.
func (t *table) column(name string, v Values) string {
	t.columns = append(t.columns, struct {
		name   string
		values Values
	}{name, v})
	c := "$" + columnLetters(len(t.columns))
	return embeddedSheet + "!" + c + "$2:" + c + "$" + strconv.Itoa(max(v.len(), 1)+1)
}

func (t *table) header(i int) string {
	return embeddedSheet + "!$" + columnLetters(i+1) + "$1"
}

// columnLetters names a column, 1 being A.
func columnLetters(n int) string {
	s := ""
	for ; n > 0; n = (n - 1) / 26 {
		s = string(rune('A'+(n-1)%26)) + s
	}
	return s
}

// cellXML is a cell of a number, NaN being no cell, or of a text.
func cellXML(at string, style int, number float64, text string, isText bool) string {
	open := `<c r="` + at + `"`
	if style > 0 {
		open += ` s="` + strconv.Itoa(style) + `"`
	}
	switch {
	case isText && text != "":
		return open + ` t="inlineStr"><is><t xml:space="preserve">` + escape(text) + `</t></is></c>`
	case !isText && !math.IsNaN(number) && !math.IsInf(number, 0):
		return open + `><v>` + numberText(number) + `</v></c>`
	}
	return ""
}

func (t *table) workbook() ([]byte, error) {
	rows := 0
	for _, c := range t.columns {
		rows = max(rows, c.values.len())
	}
	if rows*len(t.columns) > maxPoints {
		return nil, invalidSpec("too many points")
	}
	var formats []string
	styles := make([]int, len(t.columns))
	for i, c := range t.columns {
		if f := c.values.FormatCode; f != "" && f != "General" && c.values.Numbers != nil {
			if !limits.FormatFits(f, limits.NumberFormatLength) {
				return nil, invalidSpec("a number format has at most 254 characters")
			}
			j := slices.Index(formats, f)
			if j < 0 {
				j = len(formats)
				formats = append(formats, f)
			}
			styles[i] = j + 1
		}
	}
	const head = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
	var sheet strings.Builder
	sheet.WriteString(head + `<worksheet xmlns="` + nsS + `"><sheetData>`)
	for r := range rows + 1 {
		n := strconv.Itoa(r + 1)
		sheet.WriteString(`<row r="` + n + `">`)
		for i, c := range t.columns {
			at := columnLetters(i+1) + n
			switch v := c.values; {
			case r == 0:
				sheet.WriteString(cellXML(at, 0, 0, c.name, true))
			case r-1 < len(v.Texts):
				sheet.WriteString(cellXML(at, 0, 0, v.Texts[r-1], true))
			case r-1 < len(v.Numbers):
				sheet.WriteString(cellXML(at, styles[i], v.Numbers[r-1], "", false))
			}
		}
		sheet.WriteString("</row>")
	}
	sheet.WriteString("</sheetData></worksheet>")

	var st strings.Builder
	st.WriteString(head + `<styleSheet xmlns="` + nsS + `">`)
	if len(formats) > 0 {
		st.WriteString(`<numFmts count="` + strconv.Itoa(len(formats)) + `">`)
		for i, f := range formats {
			st.WriteString(`<numFmt numFmtId="` + strconv.Itoa(164+i) + `" formatCode="` + escape(f) + `"/>`)
		}
		st.WriteString(`</numFmts>`)
	}
	st.WriteString(`<fonts count="1"><font><sz val="11"/><name val="Calibri"/><family val="2"/></font></fonts>` +
		`<fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills>` +
		`<borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders>` +
		`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
		`<cellXfs count="` + strconv.Itoa(len(formats)+1) + `"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>`)
	for i := range formats {
		st.WriteString(`<xf numFmtId="` + strconv.Itoa(164+i) + `" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>`)
	}
	st.WriteString(`</cellXfs><cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`)

	pkg := opc.New()
	main, err := pkg.Add("/xl/workbook.xml", ctWorkbook, []byte(head+`<workbook xmlns="`+nsS+`" xmlns:r="`+nsR+
		`"><sheets><sheet name="`+embeddedSheet+`" sheetId="1" r:id="rId1"/></sheets></workbook>`))
	if err != nil {
		return nil, err
	}
	if _, err := pkg.Add("/xl/worksheets/sheet1.xml", ctSheet, []byte(sheet.String())); err != nil {
		return nil, err
	}
	if _, err := pkg.Add("/xl/styles.xml", ctStyles, []byte(st.String())); err != nil {
		return nil, err
	}
	pkg.Relationships().Add(relDocRoot, main)
	rels, err := main.Relationships()
	if err != nil {
		return nil, err
	}
	rels.Set(opc.Relationship{ID: "rId1", Type: nsR + "/worksheet", Target: "worksheets/sheet1.xml"})
	rels.Set(opc.Relationship{ID: "rId2", Type: nsR + "/styles", Target: "styles.xml"})
	var out bytes.Buffer
	if _, err := pkg.WriteTo(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
