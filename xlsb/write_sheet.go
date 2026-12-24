package xlsb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/bridge"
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

// sheet returns the records of a worksheet. cells, when not nil, holds its
// rows, and root has none.
func (e *exporter) sheet(p *opc.Part, root markup.Node, cells *bridge.SheetRows) (records, error) {
	name := p.Name()
	if e.current >= 0 {
		name = e.sheets[e.current].name
	}
	if !root.Is(nsMain, "worksheet") {
		// A dialog or macro sheet keeps the part it had.
		e.lose("xlsb.sheet-kind", p.Name(), "", "the sheet is not a worksheet")
	}
	var data records
	var bounds rfx
	var err error
	if cells != nil {
		bounds, err = e.storedData(&data, name, cells)
	} else {
		bounds, err = e.sheetData(&data, name, child(root, "sheetData"), children(child(root, "cols"), "col"))
	}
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
	// The few records after the cells fit in the same room.
	r = append(slices.Grow(r, len(data)+64), data...)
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
	// The cells of all rows, one after another.
	var cells []xmlCell
	row := -1
	for _, n := range children(data, "row") {
		x := xmlRow{node: n, num: attrInt(n, "r", row+2) - 1}
		if x.num <= row || x.num > maxRow {
			return bounds, diag.NewError(diag.ErrInvalid, "xlsb.row-invalid", diag.Location{Sheet: sheet}, "rows are out of order")
		}
		row = x.num
		col, first := -1, len(cells)
		for c := range n.Elements() {
			if !c.Is(nsMain, "c") {
				continue
			}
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
			// Full blocks are left to the rows that point into them; a
			// growing slice would be copied again and again.
			if len(cells) == cap(cells) {
				moved := make([]xmlCell, len(cells)-first, max(4096, 2*(len(cells)-first)))
				copy(moved, cells[first:])
				cells, first = moved, 0
			}
			cells = append(cells, xmlCell{node: c, col: at})
		}
		if len(cells) > first {
			x.cells = cells[first:len(cells):len(cells)]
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
	// One record for each row and cell, and a few for what they share.
	records := len(rows) + 16
	for i := range rows {
		records += len(rows[i].cells)
	}
	*out = slices.Grow(*out, records)
	w := &cellWriter{e: e, out: out, style: style, sheet: sheet, shared: map[int]*sharedGroup{},
		areas: areas, arrays: map[[2]int]arrayGroup{}}
	for i := range rows {
		x := &rows[i]
		var spans [][2]int
		for _, c := range x.cells {
			spans = addColumn(spans, c.col)
		}
		w.rowHeader(x.num, rowFormatOf(x.node), spans)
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
	slab   []byte
}

// rowFormat is what a row record says of the row itself. The height is in
// twentieths of a point.
type rowFormat struct {
	flags, height, style int
	phonetic             bool
}

// The attributes of a row element that are flags of its record.
var rowFlags = [...]struct {
	name string
	mask int
}{{"thickTop", 1}, {"thickBot", 2}, {"collapsed", 0x800}, {"hidden", 0x1000}, {"customHeight", 0x2000},
	{"customFormat", 0x4000}}

// rowFormatOf reads a row element, which is zero for a row the sheet does not
// have.
func rowFormatOf(n markup.Node) rowFormat {
	if n.IsZero() {
		return rowFormat{height: 300}
	}
	f := rowFormat{flags: attrInt(n, "outlineLevel", 0) & 7 << 8,
		// A height without customHeight is only the one the row was drawn with.
		height: int(math.Round(attrFloat(n, "ht", 15) * 20)),
		style:  attrInt(n, "s", 0), phonetic: attrBool(n, "ph", false)}
	for _, a := range rowFlags {
		if attrBool(n, a.name, false) {
			f.flags |= a.mask
		}
	}
	return f
}

// addColumn adds a column to the columns used in a row, kept for each run of
// 1,024. Columns are added in order.
func addColumn(spans [][2]int, col int) [][2]int {
	if k := len(spans); k > 0 && spans[k-1][0]>>10 == col>>10 {
		spans[k-1][1] = col
		return spans
	}
	return append(spans, [2]int{col, col})
}

func (w *cellWriter) rowHeader(num int, f rowFormat, spans [][2]int) {
	b := make(body, 0, 32)
	b.u32(num, f.style)
	b.u16(f.height, f.flags)
	if f.phonetic {
		b.u8(1)
	} else {
		b.u8(0)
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

func (w *cellWriter) value(c markup.Node, row, col int) value {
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
		return w.errorValue(text, row, col)
	case "d":
		return w.dateValue(text, row, col)
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return value{}
	}
	return value{kind: rtCellReal, number: f}
}

func (w *cellWriter) errorValue(text string, row, col int) value {
	code, ok := errorCode(text)
	if !ok {
		w.e.loss.Add("xlsb.error-value", diag.Approximated, diag.Location{Sheet: w.sheet, Cell: cellName(row, col)},
			"an error value the format cannot hold is written as #VALUE!")
	}
	return value{kind: rtCellError, code: code}
}

func (w *cellWriter) dateValue(text string, row, col int) value {
	if serial, ok := w.e.serial(text); ok {
		w.e.loss.Add("xlsb.date-cell", diag.Approximated, diag.Location{Sheet: w.sheet, Cell: cellName(row, col)},
			"a date is written as its serial number")
		return value{kind: rtCellReal, number: serial}
	}
	return value{kind: rtCellSt, text: text}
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

// cellBodyRoom is what the record of a cell with a number or a shared string
// takes at most, and a little more.
const cellBodyRoom = 24

// cellBody returns an empty body for the record of a cell, cut from a block
// that many share. A longer record moves to room of its own.
func (w *cellWriter) cellBody() body {
	if len(w.slab) < cellBodyRoom {
		w.slab = make([]byte, 1024*cellBodyRoom)
	}
	b := body(w.slab[:0:cellBodyRoom])
	w.slab = w.slab[cellBodyRoom:]
	return b
}

// cellFormula is what the f element of a cell says. node is the element, for
// what only an array formula and a data table have.
type cellFormula struct {
	present, always bool
	kind, text, ref string
	si              int
	node            markup.Node
}

func (w *cellWriter) cell(row int, x xmlCell) error {
	c := x.node
	if c.IsZero() {
		w.filler(row, x)
		return nil
	}
	if attr(c, "cm") != "" {
		w.e.loss.Add("xlsb.dynamic-array", diag.Approximated, diag.Location{Sheet: w.sheet, Cell: cellName(row, x.col)},
			"a dynamic array formula is written as an array formula")
	}
	v := w.value(c, row, x.col)
	var f cellFormula
	if n := child(c, "f"); !n.IsZero() {
		f = cellFormula{present: true, always: attrBool(n, "ca", false), kind: attr(n, "t"), text: n.Text(),
			ref: attr(n, "ref"), si: attrInt(n, "si", -1), node: n}
	}
	return w.put(row, x.col, attrInt(c, "s", 0), v, f, x.last)
}

// put writes the record of a cell. last is as in xmlCell.
func (w *cellWriter) put(row, col, style int, v value, f cellFormula, last int) error {
	e := w.e
	// The name of the cell, which only a loss or an error needs.
	ref := func() string { return cellName(row, col) }
	var rgce, extra []byte
	var after *Record
	var always bool
	fail := func(err string) {
		e.loss.Add("xlsb.formula", diag.Omitted, diag.Location{Sheet: w.sheet, Cell: ref()},
			"a formula is not written, and its cell keeps the value: "+err)
	}
	encode := func(text string, use tokens.Use) ([]byte, []byte, bool) {
		rgce, extra, err := e.tokens(unescape(text), use, row, col)
		if err != nil {
			fail(err.Error())
			return nil, nil, false
		}
		return rgce, extra, true
	}
	var table *body
	if f.present {
		always = f.always
		text := f.text
		switch f.kind {
		case "shared":
			g := w.shared[f.si]
			if area, ok := parseRFX(f.ref); ok && text != "" && g == nil {
				g = &sharedGroup{row: row, col: col, ref: area}
				w.shared[f.si] = g
				if rpn, more, ok := encode(text, tokens.SharedUse); ok {
					var b body
					b.rfx(area)
					b.parsed(rpn, more)
					after = &Record{rtShrFmla, b}
					g.written = true
				}
			}
			switch {
			case g != nil && g.written && g.ref.holds(row, col) && (text == "" || after != nil):
				rgce, extra = tokens.AppendExp(tokens.XLSB, nil, nil, g.row+1, g.col+1)
			case text != "":
				rgce, extra, _ = encode(text, tokens.CellUse)
			default:
				fail("its shared formula is missing")
			}
		case "array":
			area := arrayRange(f.node, row, col)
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
				w.arrays[[2]int{row, col}] = arrayGroup{row, col, area}
				rgce, extra = tokens.AppendExp(tokens.XLSB, nil, nil, row+1, col+1)
			}
		case "dataTable":
			area, ok := parseRFX(f.ref)
			if !ok {
				fail("a data table without a range")
				break
			}
			b := &body{}
			b.rfx(area)
			for _, n := range [...]string{"r1", "r2"} {
				at, _ := parseRFX(attr(f.node, n))
				b.u32(at.r1, at.c1)
			}
			flags := 0
			for i, n := range [...]string{"dtr", "dt2D", "del1", "del2", "ca"} {
				if attrBool(f.node, n, false) {
					flags |= 1 << i
				}
			}
			b.u8(flags)
			table = b
		default:
			rgce, extra, _ = encode(text, tokens.CellUse)
		}
	} else {
		if a, ok := w.covering(last); ok {
			rgce, extra = tokens.AppendExp(tokens.XLSB, nil, nil, a.row+1, a.col+1)
		}
	}

	b := w.cellBody()
	b.u32(col, style&0xFFFFFF)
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
				return limits.Exceeded("MaxFormulaLength", int64(e.lim.MaxFormulaLength), diag.Location{Sheet: w.sheet, Cell: ref()})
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

// storedData is sheetData for a sheet whose cells are held in memory. It has no
// array formulas, whose cells would need more records.
func (e *exporter) storedData(out *records, sheet string, rows *bridge.SheetRows) (rfx, error) {
	bounds := rfx{-1, -1, -1, -1}
	for i := range rows.Rows {
		x := rows.Row(i)
		if x.Cells == 0 {
			continue
		}
		for range x.Cells {
			if err := e.stop.Step(); err != nil {
				return bounds, err
			}
		}
		num, first, last := x.Num-1, rows.Column(i, 0)-1, rows.Column(i, x.Cells-1)-1
		if bounds.r1 < 0 {
			bounds = rfx{num, num, first, last}
		}
		bounds.r2 = num
		bounds.c1, bounds.c2 = min(bounds.c1, first), max(bounds.c2, last)
	}
	e.held += rows.Cells

	*out = slices.Grow(*out, rows.Rows+rows.Cells+16)
	w := &cellWriter{e: e, out: out, sheet: sheet, shared: map[int]*sharedGroup{}}
	var c bridge.SheetCell
	var spans [][2]int
	for i := range rows.Rows {
		x := rows.Row(i)
		num := x.Num - 1
		spans = spans[:0]
		for j := range x.Cells {
			spans = addColumn(spans, rows.Column(i, j)-1)
		}
		w.rowHeader(num, storedRowFormat(x), spans)
		for j := range x.Cells {
			if err := e.stop.Step(); err != nil {
				return bounds, err
			}
			rows.Cell(i, j, &c)
			col := c.Column - 1
			v := w.storedValue(&c, num, col)
			var f cellFormula
			if c.HasFormula {
				f = cellFormula{present: true, always: c.Always, text: c.Formula, ref: c.FormulaRange, si: c.SharedIndex}
				if c.Shared {
					f.kind = "shared"
				}
			}
			if err := w.put(num, col, asAttribute(uint64(c.Style), 0), v, f, 0); err != nil {
				return bounds, err
			}
		}
	}
	return bounds, nil
}

// asAttribute is n as attrInt reads it: a number an int cannot hold is def.
func asAttribute(n uint64, def int) int {
	if n > math.MaxInt {
		return def
	}
	return int(n)
}

// storedRowFormat is rowFormatOf for a row held in memory.
func storedRowFormat(x bridge.SheetRow) rowFormat {
	height := 15.0
	if x.HasHeight {
		height = x.Height
	}
	f := rowFormat{flags: x.Outline & 7 << 8, height: int(math.Round(height * 20)),
		style: asAttribute(uint64(x.Style), 0), phonetic: x.Phonetic}
	// In the order of rowFlags.
	for i, set := range [...]bool{x.ThickTop, x.ThickBot, x.Collapsed, x.Hidden, x.CustomHeight, x.CustomFormat} {
		if set {
			f.flags |= rowFlags[i].mask
		}
	}
	return f
}

// storedValue is value for a cell held in memory.
func (w *cellWriter) storedValue(c *bridge.SheetCell, row, col int) value {
	if c.Type == "inlineStr" {
		return value{kind: rtCellSt, text: unescape(c.Text)}
	}
	if !c.HasValue {
		return value{}
	}
	switch c.Type {
	case "s":
		if c.Index > math.MaxInt {
			return value{}
		}
		return value{kind: rtCellIsst, index: int(c.Index)}
	case "str":
		return value{kind: rtCellSt, text: unescape(c.Text)}
	case "b":
		return value{kind: rtCellBool, index: boolInt(c.Index == 1)}
	case "e":
		return w.errorValue(c.Text, row, col)
	case "d":
		return w.dateValue(c.Text, row, col)
	}
	if math.IsNaN(c.Number) || math.IsInf(c.Number, 0) {
		return value{}
	}
	return value{kind: rtCellReal, number: c.Number}
}
