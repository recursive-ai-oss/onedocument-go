package biff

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
	"recursiveai.org/go/onedocument/spreadsheet"
)

// area is a range of cells, counted from 0.
type area struct{ r1, r2, c1, c2 int }

func (a area) holds(row, col int) bool {
	return row >= a.r1 && row <= a.r2 && col >= a.c1 && col <= a.c2
}

func parseArea(s string) (area, bool) {
	g, err := spreadsheet.ParseRange(s)
	if err != nil {
		return area{}, false
	}
	return area{g.From.Row - 1, g.To.Row - 1, g.From.Column - 1, g.To.Column - 1}, true
}

// clip cuts a range to the grid of the format, and reports whether any of it
// is inside.
func (a area) clip() (area, bool) {
	a.r2, a.c2 = min(a.r2, maxRow), min(a.c2, maxCol)
	return a, a.r1 <= maxRow && a.c1 <= maxCol && a.r1 <= a.r2 && a.c1 <= a.c2
}

// ref8 appends a range as two rows and two columns.
func (b *body) ref8(a area) { b.u16(a.r1, a.r2, a.c1, a.c2) }

type xmlRow struct {
	node  markup.Node
	num   int
	cells []xmlCell
}

type xmlCell struct {
	node markup.Node // zero for a cell only a formula's range covers
	col  int
	// The first of the ranges of sheetWriter.areas that covers it, from 1; 0
	// for none.
	area int
}

// group is a shared formula, array formula or data table of a sheet being
// written.
type writeGroup struct {
	row, col int // of the first cell
	ref      area
	table    bool
}

type sheetWriter struct {
	e      *exporter
	s      *outSheet
	name   string
	out    *records
	cols   []markup.Node
	shared map[int]*writeGroup
	// The ranges of array formulas and data tables of more than one cell, and
	// what has been written of them, by their first cell.
	areas  []area
	arrays map[[2]int]writeGroup
	// A run of numbers or blanks waiting to be written as one record.
	run struct {
		row, col int
		typ      uint16
		items    []body
	}
	rowStyles map[int]int
}

func (w *sheetWriter) flush() {
	n := len(w.run.items)
	if n == 0 {
		return
	}
	var b body
	b.u16(w.run.row, w.run.col)
	for _, item := range w.run.items {
		b.bytes(item)
	}
	typ := w.run.typ
	switch {
	case n > 1 && typ == recRK:
		typ = recMulRk
		b.u16(w.run.col + n - 1)
	case n > 1:
		typ = recMulBlank
		b.u16(w.run.col + n - 1)
	}
	w.out.put(typ, b)
	w.run.items = w.run.items[:0]
}

func (w *sheetWriter) add(row, col int, typ uint16, item body) {
	if len(w.run.items) > 0 && (w.run.typ != typ || w.run.row != row || w.run.col+len(w.run.items) != col) {
		w.flush()
	}
	if len(w.run.items) == 0 {
		w.run.row, w.run.col, w.run.typ = row, col, typ
	}
	w.run.items = append(w.run.items, item)
}

// style returns the cell format a cell the sheet does not have shows.
func (w *sheetWriter) style(row, col int) int {
	if s, ok := w.rowStyles[row]; ok {
		return s
	}
	// Columns are listed in order and apart (ECMA-376 Part 1, 18.3.1.13).
	i, _ := slices.BinarySearchFunc(w.cols, col+1, func(c markup.Node, n int) int { return attrInt(c, "max", 0) - n })
	if i < len(w.cols) && col+1 >= attrInt(w.cols[i], "min", 0) {
		return attrInt(w.cols[i], "style", 0)
	}
	return 0
}

// rows reads the rows and cells of a sheet, leaving out those past the grid of
// the format.
func (w *sheetWriter) rows() ([]xmlRow, error) {
	var rows []xmlRow
	row, outside := -1, false
	cells := 0
	for _, n := range children(child(w.s.root, "sheetData"), "row") {
		x := xmlRow{node: n, num: attrInt(n, "r", row+2) - 1}
		if x.num <= row {
			return nil, diag.NewError(diag.ErrInvalid, "xls.row-invalid", diag.Location{Sheet: w.name}, "rows are out of order")
		}
		row = x.num
		col := -1
		for _, c := range children(n, "c") {
			at := col + 1
			if v := attr(c, "r"); v != "" {
				if ref, err := spreadsheet.ParseRef(v); err == nil {
					at = ref.Column - 1
				}
			}
			if at <= col {
				return nil, diag.NewError(diag.ErrInvalid, "xls.cell-column-invalid", diag.Location{Sheet: w.name}, "cells are out of order")
			}
			col = at
			if err := w.e.stop.Step(); err != nil {
				return nil, err
			}
			if at > maxCol || x.num > maxRow {
				outside = true
				continue
			}
			if cells++; cells > w.e.lim.MaxCells {
				return nil, limits.Exceeded("MaxCells", int64(w.e.lim.MaxCells), diag.Location{Sheet: w.name})
			}
			x.cells = append(x.cells, xmlCell{node: c, col: at})
		}
		if x.num <= maxRow {
			rows = append(rows, x)
		}
	}
	if outside {
		w.e.lose("xls.grid", w.name, "", "cells past row 65,536 or column IV are not written")
	}
	return w.fill(rows, cells)
}

// rangeOf is the range of an array formula or data table whose first cell is at
// row and col.
func rangeOf(f markup.Node, row, col int) area {
	a, ok := parseArea(attr(f, "ref"))
	if !ok || a.r1 != row || a.c1 != col {
		return area{row, row, col, col}
	}
	a, _ = a.clip()
	return a
}

// fill adds the rows and cells that the ranges of array formulas and data
// tables cover and the sheet does not have: each needs a record that points at
// the formula ([MS-XLS] 2.4.4).
func (w *sheetWriter) fill(rows []xmlRow, cells int) ([]xmlRow, error) {
	w.e.held += cells
	for _, x := range rows {
		for _, c := range x.cells {
			f := child(c.node, "f")
			if f.IsZero() || attr(f, "t") != "array" && attr(f, "t") != "dataTable" {
				continue
			}
			a := rangeOf(f, x.num, c.col)
			if a.r1 == a.r2 && a.c1 == a.c2 {
				continue
			}
			n := (a.r2 - a.r1 + 1) * (a.c2 - a.c1 + 1)
			if limit := min(w.e.lim.MaxCells, limits.Covered(w.e.held, w.e.lim.MaxCells)); n > limit-w.e.covered {
				return nil, limits.Exceeded("MaxCells", int64(limit), diag.Location{Sheet: w.name})
			}
			w.e.covered += n
			w.areas = append(w.areas, a)
		}
	}
	if len(w.areas) == 0 {
		return rows, nil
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
	for i, a := range w.areas {
		for row := a.r1; row <= a.r2; row++ {
			if err := w.e.stop.Step(); err != nil {
				return nil, err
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
				if x.cells[k].area == 0 {
					x.cells[k].area = i + 1
				}
			}
		}
	}
	for _, p := range byRow {
		if p.cols != nil {
			slices.SortFunc(rows[p.row].cells, func(a, b xmlCell) int { return a.col - b.col })
		}
	}
	slices.SortFunc(rows, func(a, b xmlRow) int { return a.num - b.num })
	return rows, nil
}

// defaultRowHeight is that of the sheet, in twips.
func defaultRowHeight(root markup.Node) int {
	return twips(attrFloat(child(root, "sheetFormatPr"), "defaultRowHeight", 15))
}

func twips(points float64) int { return int(math.Round(max(0, min(points, 409.5)) * 20)) }

func (w *sheetWriter) rowRecord(x *xmlRow, height int) {
	n := x.node
	flags, style := 0x100, firstCellXF
	if !n.IsZero() {
		flags |= attrInt(n, "outlineLevel", 0) & 7
		if attrBool(n, "collapsed", false) {
			flags |= 0x10
		}
		if attrBool(n, "hidden", false) {
			flags |= 0x20
		}
		if attrBool(n, "customHeight", false) {
			flags |= 0x40
		}
		if attr(n, "ht") != "" {
			height = twips(attrFloat(n, "ht", 15))
		}
		if attrBool(n, "customFormat", false) {
			flags |= 0x80
			style = w.e.styles.cellXF(attrInt(n, "s", 0))
		}
		if attrBool(n, "thickTop", false) {
			flags |= 1 << 28
		}
		if attrBool(n, "thickBot", false) {
			flags |= 1 << 29
		}
		if attrBool(n, "ph", false) {
			flags |= 1 << 30
		}
	}
	first, end := 0, 0
	if len(x.cells) > 0 {
		first, end = x.cells[0].col, x.cells[len(x.cells)-1].col+1
	}
	var b body
	b.u16(x.num, first, end, height, 0, 0)
	b.u32(flags&^0x0FFF0000 | style<<16)
	w.out.put(recRow, b)
}

// sheetData writes the rows in blocks of 32 with their cells after them
// ([MS-XLS] 2.1.7.20.6), and returns the used range.
func (w *sheetWriter) sheetData(rows []xmlRow) (bounds area, used bool, err error) {
	bounds = area{maxRow, 0, maxCol, 0}
	for _, x := range rows {
		if !x.node.IsZero() && attrBool(x.node, "customFormat", false) {
			w.rowStyles[x.num] = attrInt(x.node, "s", 0)
		}
		if len(x.cells) > 0 {
			used = true
			bounds.r1, bounds.r2 = min(bounds.r1, x.num), max(bounds.r2, x.num)
			bounds.c1, bounds.c2 = min(bounds.c1, x.cells[0].col), max(bounds.c2, x.cells[len(x.cells)-1].col)
		}
	}
	height := defaultRowHeight(w.s.root)
	for start := 0; start < len(rows); start += 32 {
		block := rows[start:min(start+32, len(rows))]
		for i := range block {
			w.rowRecord(&block[i], height)
		}
		for _, x := range block {
			for _, c := range x.cells {
				if err := w.e.stop.Step(); err != nil {
					return area{}, false, err
				}
				if err := w.cell(x.num, c); err != nil {
					return bounds, used, err
				}
				if int64(len(*w.out)) > w.e.lim.MaxPartSize {
					return bounds, used, limits.Exceeded("MaxPartSize", w.e.lim.MaxPartSize, diag.Location{Sheet: w.name})
				}
			}
			w.flush()
		}
	}
	return bounds, used, nil
}

type cellKind int

const (
	valueNone cellKind = iota
	valueNumber
	valueString
	valueBool
	valueError
)

type cellValue struct {
	kind   cellKind
	number float64
	index  int // of a shared string
	code   byte
	text   sstEntry
}

func (w *sheetWriter) value(c markup.Node, ref string) cellValue {
	v := child(c, "v")
	typ := attr(c, "t")
	if typ == "inlineStr" {
		is := child(c, "is")
		if is.IsZero() {
			return cellValue{}
		}
		return cellValue{kind: valueString, index: -1, text: w.e.richString(is)}
	}
	if v.IsZero() {
		return cellValue{}
	}
	text := v.Text()
	number := func(f float64) cellValue { return cellValue{kind: valueNumber, number: f} }
	switch typ {
	case "s":
		i, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil || i < 0 || i >= w.e.sstSource {
			return cellValue{}
		}
		return cellValue{kind: valueString, index: i, text: w.e.sst[i]}
	case "str":
		return cellValue{kind: valueString, index: -1, text: sstEntry{text: units(unescape(text), 32767)}}
	case "b":
		return cellValue{kind: valueBool, index: boolInt(text == "1" || text == "true")}
	case "e":
		code := errorCode(text)
		if code == 0x0F && text != "#VALUE!" {
			w.e.loss.Add("xls.error-value", diag.Approximated, diag.Location{Sheet: w.name, Cell: ref},
				"an error value the format cannot hold is written as #VALUE!")
		}
		return cellValue{kind: valueError, code: code}
	case "d":
		if serial, ok := dateSerial(text, w.e.dates); ok {
			w.e.loss.Add("xls.date-cell", diag.Approximated, diag.Location{Sheet: w.name, Cell: ref},
				"a date is written as its serial number")
			return number(serial)
		}
		return cellValue{kind: valueString, index: -1, text: sstEntry{text: units(text, 32767)}}
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return cellValue{}
	}
	return number(f)
}

func dateSerial(text string, system numfmt.DateSystem) (float64, bool) {
	text = strings.TrimSuffix(text, "Z")
	for _, layout := range [...]string{"2006-01-02T15:04:05.999999999", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := parseTime(layout, text); err == nil {
			return system.SerialDateTime(t)
		}
	}
	return 0, false
}

// rkNumber returns the RkNumber (2.5.217) that holds v exactly.
func rkNumber(v float64) (uint32, bool) {
	for hundredths := range uint32(2) {
		s := v
		if hundredths == 1 {
			s = float64(v * 100)
		}
		if s == math.Trunc(s) && s >= -(1<<29) && s < 1<<29 && !(s == 0 && math.Signbit(s)) {
			if r := uint32(int32(s)<<2) | 2 | hundredths; rk(r) == v {
				return r, true
			}
		}
		if x := math.Float64bits(s); x&0x3FFFFFFFF == 0 {
			if r := uint32(x>>32) | hundredths; rk(r) == v {
				return r, true
			}
		}
	}
	return 0, false
}

func (w *sheetWriter) cell(row int, x xmlCell) error {
	e, c, col := w.e, x.node, x.col
	ref := cellName(row, col)
	if c.IsZero() {
		return w.filler(row, x)
	}
	xf := e.styles.cellXF(attrInt(c, "s", 0))
	if attr(c, "cm") != "" {
		e.loss.Add("xls.dynamic-array", diag.Approximated, diag.Location{Sheet: w.name, Cell: ref},
			"a dynamic array formula is written as an array formula")
	}
	fail := func(err string) {
		e.loss.Add("xls.formula", diag.Omitted, diag.Location{Sheet: w.name, Cell: ref},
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
	v := w.value(c, ref)
	var rgce, extra []byte
	var after records // the record of a shared formula, array or data table
	always, shared := false, false
	f := child(c, "f")
	if !f.IsZero() {
		always = attrBool(f, "ca", false)
		text := f.Text()
		switch attr(f, "t") {
		case "shared":
			si := attrInt(f, "si", -1)
			g := w.shared[si]
			started := false
			if a, ok := parseArea(attr(f, "ref")); ok && text != "" && g == nil {
				if a, ok = a.clip(); ok {
					if rpn, more, ok := encode(text, tokens.SharedUse); ok {
						g = &writeGroup{row: row, col: col, ref: a}
						w.shared[si], started = g, true
						var b body
						b.u16(a.r1, a.r2)
						b.u8(a.c1, a.c2, 0, 0)
						b.u16(len(rpn))
						b.bytes(rpn)
						b.bytes(more)
						after.put(recSharedFormula, b)
					}
				}
			}
			switch {
			case g != nil && g.ref.holds(row, col) && (text == "" || started):
				rgce, extra = tokens.AppendExp(tokens.BIFF8, nil, nil, g.row+1, g.col+1)
				shared = true
			case text != "":
				rgce, extra, _ = encode(text, tokens.CellUse)
			default:
				fail("its shared formula is missing")
			}
		case "array":
			a := rangeOf(f, row, col)
			if rpn, more, ok := encode(text, tokens.ArrayUse); ok {
				var b body
				b.u16(a.r1, a.r2)
				b.u8(a.c1, a.c2)
				b.u16(boolInt(always))
				b.u32(0)
				b.u16(len(rpn))
				b.bytes(rpn)
				b.bytes(more)
				after.put(recArray, b)
				w.arrays[[2]int{row, col}] = writeGroup{row: row, col: col, ref: a}
				rgce, extra = tokens.AppendExp(tokens.BIFF8, nil, nil, row+1, col+1)
			}
		case "dataTable":
			a := rangeOf(f, row, col)
			flags := 0
			for _, p := range []struct {
				name string
				mask int
			}{{"ca", 1}, {"dtr", 4}, {"dt2D", 8}, {"del1", 0x10}, {"del2", 0x20}} {
				if attrBool(f, p.name, false) {
					flags |= p.mask
				}
			}
			var b body
			b.u16(a.r1, a.r2)
			b.u8(a.c1, a.c2)
			b.u16(flags)
			for _, n := range [...]string{"r1", "r2"} {
				at, ok := parseArea(attr(f, n))
				if ok && (at.r1 > maxRow || at.c1 > maxCol) {
					fail("an input cell is past the grid")
				}
				b.u16(at.r1, at.c1)
			}
			after.put(recTable, b)
			w.arrays[[2]int{row, col}] = writeGroup{row: row, col: col, ref: a, table: true}
			rgce = tableTokens(row, col)
		default:
			rgce, extra, _ = encode(text, tokens.CellUse)
		}
	} else {
		rgce, extra = w.covering(x)
	}

	var head body
	head.u16(row, col, xf)
	if rgce == nil {
		switch v.kind {
		case valueNone:
			var b body
			b.u16(xf)
			w.add(row, col, recBlank, b)
		case valueNumber:
			if n, ok := rkNumber(v.number); ok {
				var b body
				b.u16(xf)
				b.u32(int(n))
				w.add(row, col, recRK, b)
				return nil
			}
			w.flush()
			head.f64(v.number)
			w.out.put(recNumber, head)
		case valueString:
			w.flush()
			i := v.index
			if i < 0 {
				i = e.shared(v.text)
			}
			e.sstTotal++
			head.u32(i)
			w.out.put(recLabelSST, head)
		case valueBool:
			w.flush()
			head.u8(v.index, 0)
			w.out.put(recBoolErr, head)
		case valueError:
			w.flush()
			head.u8(int(v.code), 1)
			w.out.put(recBoolErr, head)
		}
		return nil
	}
	w.flush()
	var text []uint16
	switch v.kind {
	case valueNumber:
		head.f64(v.number)
	case valueBool:
		head.u8(1, 0, v.index, 0, 0, 0, 0xFF, 0xFF)
	case valueError:
		head.u8(2, 0, int(v.code), 0, 0, 0, 0xFF, 0xFF)
	case valueString:
		if text = v.text.text; len(text) > 0 {
			head.u8(0, 0, 0, 0, 0, 0, 0xFF, 0xFF)
		} else {
			head.u8(3, 0, 0, 0, 0, 0, 0xFF, 0xFF)
		}
	default:
		// Nothing has been calculated yet.
		head.u8(3, 0, 0, 0, 0, 0, 0xFF, 0xFF)
		always = true
	}
	w.formulaRecord(head, always, shared, rgce, extra)
	*w.out = append(*w.out, after...)
	if len(text) > 0 {
		s := splitter{r: w.out, typ: recString}
		s.b.u16(len(text))
		s.b.u8(boolInt(wideChars(text)))
		s.chars(text)
		s.flush()
	}
	return nil
}

// formulaRecord writes a Formula record ([MS-XLS] 2.4.127) from the cell and
// the cached value in head.
func (w *sheetWriter) formulaRecord(head body, always, shared bool, rgce, extra []byte) {
	flags := 0
	if always {
		flags |= 1
	}
	if shared {
		flags |= 8
	}
	head.u16(flags)
	head.u32(0)
	head.u16(len(rgce))
	head.bytes(rgce)
	head.bytes(extra)
	w.out.put(recFormula, head)
}

// tableTokens are those of a cell of a data table: a pointer at its first
// cell.
func tableTokens(row, col int) []byte {
	b := body{0x02}
	b.u16(row, col)
	return b
}

// covering returns the tokens of a cell that an array formula or data table
// written before covers.
func (w *sheetWriter) covering(x xmlCell) (rgce, extra []byte) {
	if x.area == 0 {
		return nil, nil
	}
	at := w.areas[x.area-1]
	a, ok := w.arrays[[2]int{at.r1, at.c1}]
	switch {
	case !ok:
		return nil, nil
	case a.table:
		return tableTokens(a.row, a.col), nil
	}
	return tokens.AppendExp(tokens.BIFF8, nil, nil, a.row+1, a.col+1)
}

// filler writes a cell that only the range of an array formula or data table
// covers, in the format its row or column gives it.
func (w *sheetWriter) filler(row int, x xmlCell) error {
	col := x.col
	xf := w.e.styles.cellXF(w.style(row, col))
	rgce, extra := w.covering(x)
	if rgce == nil {
		var b body
		b.u16(xf)
		w.add(row, col, recBlank, b)
		return nil
	}
	w.flush()
	var head body
	head.u16(row, col, xf)
	// An empty string still to be calculated: it reads back as no value.
	head.u8(3, 0, 0, 0, 0, 0, 0xFF, 0xFF)
	w.formulaRecord(head, true, false, rgce, extra)
	return nil
}
