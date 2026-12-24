package xlsb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// writtenElements are the children of a worksheet this package writes, or
// that need no record of their own.
var writtenElements = map[string]bool{"sheetPr": true, "dimension": true, "sheetViews": true, "sheetFormatPr": true,
	"cols": true, "sheetData": true, "sheetProtection": true, "autoFilter": true, "mergeCells": true, "phoneticPr": true,
	"conditionalFormatting": true, "dataValidations": true, "hyperlinks": true, "printOptions": true, "pageMargins": true,
	"pageSetup": true, "headerFooter": true, "rowBreaks": true, "colBreaks": true, "drawing": true, "legacyDrawing": true,
	"legacyDrawingHF": true, "picture": true, "tableParts": true}

func (e *exporter) sheet(p *opc.Part, root markup.Node) (records, error) {
	name := p.Name()
	if e.current >= 0 {
		name = e.sheets[e.current].name
	}
	if !root.Is(nsMain, "worksheet") {
		// A dialog or macro sheet keeps the part it had.
		e.lose("xlsb.sheet-kind", p.Name(), "", "the sheet is not a worksheet")
	}
	var data records
	bounds, err := e.sheetData(&data, name, child(root, "sheetData"), children(child(root, "cols"), "col"))
	if err != nil {
		return nil, err
	}
	for c := range root.Elements() {
		if !c.Is(nsMain, c.LocalName()) || !writtenElements[c.LocalName()] {
			local := c.LocalName()
			if local == "extLst" {
				e.lose("xlsb.extension", name, "", "extensions of the sheet, such as sparklines and newer conditional formats, are not written")
			} else {
				e.lose("xlsb."+strings.ToLower(local), name, "", "the sheet's "+local+" is not written")
			}
		}
	}

	var r records
	r.add(rtBeginSheet)
	e.sheetProperties(&r, child(root, "sheetPr"))
	if bounds.r1 >= 0 {
		var b body
		b.rfx(bounds)
		r.put(rtWsDim, b)
	}
	sheetViews(&r, child(root, "sheetViews"))
	if f := child(root, "sheetFormatPr"); !f.IsZero() {
		var b body
		width := 0xFFFFFFFF
		if attr(f, "defaultColWidth") != "" {
			width = int(math.Round(attrFloat(f, "defaultColWidth", 8) * 256))
		}
		b.u32(width)
		flags := 0
		for i, n := range [...]string{"customHeight", "zeroHeight", "thickTop", "thickBottom"} {
			if attrBool(f, n, false) {
				flags |= 1 << i
			}
		}
		b.u16(attrInt(f, "baseColWidth", 8), int(math.Round(attrFloat(f, "defaultRowHeight", 15)*20)), flags)
		b.u8(attrInt(f, "outlineLevelRow", 0), attrInt(f, "outlineLevelCol", 0))
		r.put(rtWsFmtInfo, b)
	}
	if cols := children(child(root, "cols"), "col"); len(cols) > 0 {
		r.add(rtBeginColInfos)
		for _, c := range cols {
			flags := attrInt(c, "outlineLevel", 0) & 7 << 8
			for _, f := range [...]struct {
				name string
				mask int
			}{{"hidden", 1}, {"customWidth", 2}, {"bestFit", 4}, {"phonetic", 8}, {"collapsed", 0x1000}} {
				if attrBool(c, f.name, false) {
					flags |= f.mask
				}
			}
			var b body
			b.u32(attrInt(c, "min", 1)-1, attrInt(c, "max", 1)-1, int(math.Round(attrFloat(c, "width", 9.140625)*256)),
				attrInt(c, "style", 0))
			b.u16(flags)
			r.put(rtColInfo, b)
		}
		r.add(rtEndColInfos)
	}
	r.add(rtBeginSheetData)
	r = append(r, data...)
	r.add(rtEndSheetData)
	e.sheetProtection(&r, name, child(root, "sheetProtection"))
	r = append(r, e.autoFilter(child(root, "autoFilter"), name)...)
	if merged := children(child(root, "mergeCells"), "mergeCell"); len(merged) > 0 {
		var list []body
		for _, m := range merged {
			if ref, ok := parseRFX(attr(m, "ref")); ok {
				var b body
				b.rfx(ref)
				list = append(list, b)
			}
		}
		block(&r, rtBeginMergeCells, rtEndMergeCells, list, rtMergeCell)
	}
	if ph := child(root, "phoneticPr"); !ph.IsZero() {
		var b body
		b.u32(attrInt(ph, "fontId", 0), numberOf(phoneticTypes, attr(ph, "type"), 1),
			numberOf(phoneticAlign, attr(ph, "alignment"), 1))
		r.put(rtPhoneticInfo, b)
	}
	for _, c := range children(root, "conditionalFormatting") {
		e.conditionalFormat(&r, name, c)
	}
	e.validations(&r, name, child(root, "dataValidations"))
	for _, h := range children(child(root, "hyperlinks"), "hyperlink") {
		ref, ok := parseRFX(attr(h, "ref"))
		if !ok {
			continue
		}
		var b body
		b.rfx(ref)
		b.wide(relID(h)) // empty for a place in this workbook
		for _, n := range [...]string{"location", "tooltip", "display"} {
			b.wide(unescape(attr(h, n)))
		}
		r.put(rtHLink, b)
	}
	pageRecords(&r, root)
	relRecord(&r, rtDrawing, child(root, "drawing"))
	relRecord(&r, rtLegacyDrawing, child(root, "legacyDrawing"))
	relRecord(&r, rtLegacyDrawingHF, child(root, "legacyDrawingHF"))
	relRecord(&r, rtBkHim, child(root, "picture"))
	if parts := children(child(root, "tableParts"), "tablePart"); len(parts) > 0 {
		var head body
		head.u32(len(parts))
		r.put(rtBeginListParts, head)
		for _, part := range parts {
			relRecord(&r, rtListPart, part)
		}
		r.add(rtEndListParts)
	}
	r.add(rtEndSheet)
	return r, nil
}

// -- cells

type xmlRow struct {
	node  markup.Node
	num   int // from 0
	cells []xmlCell
}

type xmlCell struct {
	node markup.Node
	col  int // from 0
	// The first and last of the ranges of array formulas that cover it, from 1;
	// 0 for none.
	first, last int
}

func (e *exporter) sheetData(out *records, sheet string, data markup.Node, cols []markup.Node) (rfx, error) {
	bounds := rfx{-1, -1, -1, -1}
	var rows []xmlRow
	row := -1
	for _, n := range children(data, "row") {
		x := xmlRow{node: n, num: attrInt(n, "r", row+2) - 1}
		if x.num <= row || x.num > maxRow {
			return bounds, diag.NewError(diag.ErrInvalid, "xlsb.row-invalid", diag.Location{Sheet: sheet}, "rows are out of order")
		}
		row = x.num
		col := -1
		for _, c := range children(n, "c") {
			at := col + 1
			if v := attr(c, "r"); v != "" {
				ref, err := spreadsheet.ParseRef(v)
				if err == nil {
					at = ref.Column - 1
				}
			}
			if at <= col || at > maxCol {
				return bounds, diag.NewError(diag.ErrInvalid, "xlsb.cell-column-invalid", diag.Location{Sheet: sheet}, "cells are out of order")
			}
			col = at
			if err := e.stop.Step(); err != nil {
				return bounds, err
			}
			x.cells = append(x.cells, xmlCell{node: c, col: at})
		}
		rows = append(rows, x)
	}
	rows, areas, err := e.fillArrays(rows, sheet)
	if err != nil {
		return bounds, err
	}
	for _, x := range rows {
		if len(x.cells) == 0 {
			continue
		}
		first, last := x.cells[0].col, x.cells[len(x.cells)-1].col
		if bounds.r1 < 0 {
			bounds = rfx{x.num, x.num, first, last}
		}
		bounds.r2 = x.num
		bounds.c1, bounds.c2 = min(bounds.c1, first), max(bounds.c2, last)
	}

	rowStyles := map[int]int{}
	for _, x := range rows {
		if !x.node.IsZero() && attrBool(x.node, "customFormat", false) {
			rowStyles[x.num] = attrInt(x.node, "s", 0)
		}
	}
	slices.SortStableFunc(cols, func(a, b markup.Node) int { return attrInt(a, "min", 0) - attrInt(b, "min", 0) })
	style := func(row, col int) int {
		if s, ok := rowStyles[row]; ok {
			return s
		}
		// Columns are listed in order and apart (ECMA-376 Part 1, 18.3.1.13).
		i, _ := slices.BinarySearchFunc(cols, col+1, func(c markup.Node, n int) int { return attrInt(c, "max", 0) - n })
		if i < len(cols) && col+1 >= attrInt(cols[i], "min", 0) {
			return attrInt(cols[i], "style", 0)
		}
		return 0
	}
	w := &cellWriter{e: e, out: out, style: style, sheet: sheet, shared: map[int]*sharedGroup{},
		areas: areas, arrays: map[[2]int]arrayGroup{}}
	for i := range rows {
		x := &rows[i]
		w.rowHeader(x)
		for _, c := range x.cells {
			if err := e.stop.Step(); err != nil {
				return bounds, err
			}
			if err := w.cell(x.num, c); err != nil {
				return bounds, err
			}
		}
	}
	return bounds, nil
}

// arrayRange is the range an array formula whose first cell is at row and col
// covers.
func arrayRange(f markup.Node, row, col int) rfx {
	area, ok := parseRFX(attr(f, "ref"))
	if !ok || area.r1 != row || area.c1 != col {
		return rfx{row, row, col, col}
	}
	return area
}

// fillArrays adds the rows and cells that the ranges of array formulas cover
// and the sheet does not have. Every cell of such a range needs a record that
// points at the formula, or Excel cannot open the file. The added ones have a
// zero node.
func (e *exporter) fillArrays(rows []xmlRow, sheet string) ([]xmlRow, []rfx, error) {
	var areas []rfx
	for _, x := range rows {
		e.held += len(x.cells)
	}
	for _, x := range rows {
		for _, c := range x.cells {
			f := child(c.node, "f")
			if f.IsZero() || attr(f, "t") != "array" {
				continue
			}
			a := arrayRange(f, x.num, c.col)
			if a.r1 == a.r2 && a.c1 == a.c2 {
				continue
			}
			n := (a.r2 - a.r1 + 1) * (a.c2 - a.c1 + 1)
			if limit := min(e.lim.MaxCells, limits.Covered(e.held, e.lim.MaxCells)); n > limit-e.covered {
				return nil, nil, limits.Exceeded("MaxCells", int64(limit), diag.Location{Sheet: sheet})
			}
			e.covered += n
			areas = append(areas, a)
		}
	}
	if len(areas) == 0 {
		return rows, nil, nil
	}
	// Where each row is, and where in it each column is once a range reaches it.
	type place struct {
		row  int
		cols map[int]int
	}
	byRow := map[int]*place{}
	for i := range rows {
		byRow[rows[i].num] = &place{row: i}
	}
	for i, a := range areas {
		for row := a.r1; row <= a.r2; row++ {
			if err := e.stop.Step(); err != nil {
				return nil, nil, err
			}
			p, ok := byRow[row]
			if !ok {
				p = &place{row: len(rows)}
				byRow[row] = p
				rows = append(rows, xmlRow{num: row})
			}
			x := &rows[p.row]
			if p.cols == nil {
				p.cols = make(map[int]int, len(x.cells))
				for k, c := range x.cells {
					p.cols[c.col] = k
				}
			}
			for col := a.c1; col <= a.c2; col++ {
				k, ok := p.cols[col]
				if !ok {
					k = len(x.cells)
					p.cols[col] = k
					x.cells = append(x.cells, xmlCell{col: col})
				}
				if x.cells[k].first == 0 {
					x.cells[k].first = i + 1
				}
				x.cells[k].last = i + 1
			}
		}
	}
	for _, p := range byRow {
		if p.cols != nil {
			slices.SortFunc(rows[p.row].cells, func(a, b xmlCell) int { return a.col - b.col })
		}
	}
	slices.SortFunc(rows, func(a, b xmlRow) int { return a.num - b.num })
	return rows, areas, nil
}

type sharedGroup struct {
	row, col int
	ref      rfx
	written  bool
}

type arrayGroup struct {
	row, col int
	ref      rfx
}

type cellWriter struct {
	e *exporter
	// style returns the cell format a cell the sheet does not have shows.
	style  func(row, col int) int
	out    *records
	sheet  string
	shared map[int]*sharedGroup
	// The ranges of array formulas of more than one cell, and those written,
	// by their first cell.
	areas  []rfx
	arrays map[[2]int]arrayGroup
}

func (w *cellWriter) rowHeader(x *xmlRow) {
	n := x.node
	var b body
	flags, height, style, phonetic := 0, 300, 0, false
	if !n.IsZero() {
		flags = attrInt(n, "outlineLevel", 0) & 7 << 8
		// A height without customHeight is only the one the row was drawn with.
		height = int(math.Round(attrFloat(n, "ht", 15) * 20))
		style, phonetic = attrInt(n, "s", 0), attrBool(n, "ph", false)
	}
	for _, f := range [...]struct {
		name string
		mask int
	}{{"thickTop", 1}, {"thickBot", 2}, {"collapsed", 0x800}, {"hidden", 0x1000}, {"customHeight", 0x2000},
		{"customFormat", 0x4000}} {
		if !n.IsZero() && attrBool(n, f.name, false) {
			flags |= f.mask
		}
	}
	b.u32(x.num, style)
	b.u16(height, flags)
	if phonetic {
		b.u8(1)
	} else {
		b.u8(0)
	}
	// The columns used, for each run of 1,024.
	var spans [][2]int
	for _, c := range x.cells {
		if k := len(spans); k > 0 && spans[k-1][0]>>10 == c.col>>10 {
			spans[k-1][1] = c.col
		} else {
			spans = append(spans, [2]int{c.col, c.col})
		}
	}
	b.u32(len(spans))
	for _, s := range spans {
		b.u32(s[0], s[1])
	}
	w.out.put(rtRowHdr, b)
}

// value is what a cell holds besides its formula.
type value struct {
	kind   int // a cell record type, or 0 for none
	number float64
	index  int
	code   byte
	text   string
	rich   body
}

func (w *cellWriter) value(c markup.Node, ref string) value {
	v := child(c, "v")
	typ := attr(c, "t")
	if typ == "inlineStr" {
		is := child(c, "is")
		if is.IsZero() {
			return value{}
		}
		if !child(is, "r").IsZero() || !child(is, "rPh").IsZero() {
			return value{kind: rtCellRString, rich: w.e.rich(is, false)}
		}
		return value{kind: rtCellSt, text: unescape(child(is, "t").Text())}
	}
	if v.IsZero() {
		return value{}
	}
	text := v.Text()
	switch typ {
	case "s":
		i, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil || i < 0 {
			return value{}
		}
		return value{kind: rtCellIsst, index: i}
	case "str":
		return value{kind: rtCellSt, text: unescape(text)}
	case "b":
		return value{kind: rtCellBool, index: boolInt(text == "1" || text == "true")}
	case "e":
		code, ok := errorCode(text)
		if !ok {
			w.e.loss.Add("xlsb.error-value", diag.Approximated, diag.Location{Sheet: w.sheet, Cell: ref},
				"an error value the format cannot hold is written as #VALUE!")
		}
		return value{kind: rtCellError, code: code}
	case "d":
		if serial, ok := w.e.serial(text); ok {
			w.e.loss.Add("xlsb.date-cell", diag.Approximated, diag.Location{Sheet: w.sheet, Cell: ref},
				"a date is written as its serial number")
			return value{kind: rtCellReal, number: serial}
		}
		return value{kind: rtCellSt, text: text}
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return value{}
	}
	return value{kind: rtCellReal, number: f}
}

// serial converts the text of a date cell.
func (e *exporter) serial(text string) (float64, bool) {
	system := numfmt.Date1900
	if attrBool(child(e.book, "workbookPr"), "date1904", false) {
		system = numfmt.Date1904
	}
	return dateSerial(text, system)
}

// rk returns the RkNumber (2.5.122) that holds v exactly.
func rk(v float64) (uint32, bool) {
	for hundredths := range uint32(2) {
		s := v
		if hundredths == 1 {
			s = float64(v * 100)
		}
		if s == math.Trunc(s) && s >= -(1<<29) && s < 1<<29 && !(s == 0 && math.Signbit(s)) {
			if r := uint32(int32(s)<<2) | 2 | hundredths; rkNumber(r) == v {
				return r, true
			}
		}
	}
	return 0, false
}

func (w *cellWriter) cell(row int, x xmlCell) error {
	e, c := w.e, x.node
	ref := cellName(row, x.col)
	if c.IsZero() {
		w.filler(row, x)
		return nil
	}
	head := func() body {
		var b body
		b.u32(x.col, attrInt(c, "s", 0)&0xFFFFFF)
		return b
	}
	if attr(c, "cm") != "" {
		e.loss.Add("xlsb.dynamic-array", diag.Approximated, diag.Location{Sheet: w.sheet, Cell: ref},
			"a dynamic array formula is written as an array formula")
	}
	var rgce, extra []byte
	var after *Record
	var always bool
	fail := func(err string) {
		e.loss.Add("xlsb.formula", diag.Omitted, diag.Location{Sheet: w.sheet, Cell: ref},
			"a formula is not written, and its cell keeps the value: "+err)
	}
	encode := func(text string, use tokens.Use) ([]byte, []byte, bool) {
		rgce, extra, err := e.tokens(unescape(text), use, row, x.col)
		if err != nil {
			fail(err.Error())
			return nil, nil, false
		}
		return rgce, extra, true
	}
	v := w.value(c, ref)
	var table *body
	f := child(c, "f")
	if !f.IsZero() {
		always = attrBool(f, "ca", false)
		text := f.Text()
		switch attr(f, "t") {
		case "shared":
			si := attrInt(f, "si", -1)
			g := w.shared[si]
			if area, ok := parseRFX(attr(f, "ref")); ok && text != "" && g == nil {
				g = &sharedGroup{row: row, col: x.col, ref: area}
				w.shared[si] = g
				if rpn, more, ok := encode(text, tokens.SharedUse); ok {
					var b body
					b.rfx(area)
					b.parsed(rpn, more)
					after = &Record{rtShrFmla, b}
					g.written = true
				}
			}
			switch {
			case g != nil && g.written && g.ref.holds(row, x.col) && (text == "" || after != nil):
				rgce, extra = tokens.AppendExp(tokens.XLSB, nil, nil, g.row+1, g.col+1)
			case text != "":
				rgce, extra, _ = encode(text, tokens.CellUse)
			default:
				fail("its shared formula is missing")
			}
		case "array":
			area := arrayRange(f, row, x.col)
			if rpn, more, ok := encode(text, tokens.ArrayUse); ok {
				var b body
				b.rfx(area)
				if always {
					b.u8(1)
				} else {
					b.u8(0)
				}
				b.parsed(rpn, more)
				after = &Record{rtArrFmla, b}
				w.arrays[[2]int{row, x.col}] = arrayGroup{row, x.col, area}
				rgce, extra = tokens.AppendExp(tokens.XLSB, nil, nil, row+1, x.col+1)
			}
		case "dataTable":
			area, ok := parseRFX(attr(f, "ref"))
			if !ok {
				fail("a data table without a range")
				break
			}
			b := &body{}
			b.rfx(area)
			for _, n := range [...]string{"r1", "r2"} {
				at, _ := parseRFX(attr(f, n))
				b.u32(at.r1, at.c1)
			}
			flags := 0
			for i, n := range [...]string{"dtr", "dt2D", "del1", "del2", "ca"} {
				if attrBool(f, n, false) {
					flags |= 1 << i
				}
			}
			b.u8(flags)
			table = b
		default:
			rgce, extra, _ = encode(text, tokens.CellUse)
		}
	} else {
		if a, ok := w.covering(x.last); ok {
			rgce, extra = tokens.AppendExp(tokens.XLSB, nil, nil, a.row+1, a.col+1)
		}
	}

	b := head()
	if rgce == nil {
		switch v.kind {
		case 0:
			w.out.put(rtCellBlank, b)
		case rtCellReal:
			if n, ok := rk(v.number); ok {
				b.u32(int(n))
				w.out.put(rtCellRk, b)
			} else {
				b.f64(v.number)
				w.out.put(rtCellReal, b)
			}
		case rtCellIsst:
			b.u32(v.index)
			w.out.put(rtCellIsst, b)
		case rtCellBool:
			b.u8(v.index)
			w.out.put(rtCellBool, b)
		case rtCellError:
			b.u8(int(v.code))
			w.out.put(rtCellError, b)
		case rtCellSt:
			if len(v.text) > e.lim.MaxFormulaLength*4 {
				return limits.Exceeded("MaxFormulaLength", int64(e.lim.MaxFormulaLength), diag.Location{Sheet: w.sheet, Cell: ref})
			}
			b.wide(v.text)
			w.out.put(rtCellSt, b)
		case rtCellRString:
			w.out.put(rtCellRString, append(b, v.rich...))
		}
		if table != nil {
			w.out.put(rtTable, *table)
		}
		return nil
	}
	typ := rtFmlaString
	switch v.kind {
	case rtCellReal:
		typ = rtFmlaNum
		b.f64(v.number)
	case rtCellBool:
		typ = rtFmlaBool
		b.u8(v.index)
	case rtCellError:
		typ = rtFmlaError
		b.u8(int(v.code))
	case rtCellSt:
		b.wide(v.text)
	default:
		// Nothing has been calculated yet.
		b.wide("")
		always = true
	}
	flags := 0
	if always {
		flags = 2
	}
	b.u16(flags)
	b.parsed(rgce, extra)
	w.out.put(typ, b)
	if after != nil {
		*w.out = append(*w.out, *after)
	}
	return nil
}

// covering returns the array formula written for the range of the given
// number, from 1.
func (w *cellWriter) covering(n int) (arrayGroup, bool) {
	if n == 0 {
		return arrayGroup{}, false
	}
	a, ok := w.arrays[[2]int{w.areas[n-1].r1, w.areas[n-1].c1}]
	return a, ok
}

// filler writes a cell that only an array formula's range covers, in the
// format its row or column gives it.
func (w *cellWriter) filler(row int, x xmlCell) {
	var b body
	b.u32(x.col, w.style(row, x.col))
	if a, ok := w.covering(x.first); ok {
		rgce, extra := tokens.AppendExp(tokens.XLSB, nil, nil, a.row+1, a.col+1)
		// An empty string still to be calculated: it reads back as no value.
		b.wide("")
		b.u16(2)
		b.parsed(rgce, extra)
		w.out.put(rtFmlaString, b)
		return
	}
	w.out.put(rtCellBlank, b)
}
