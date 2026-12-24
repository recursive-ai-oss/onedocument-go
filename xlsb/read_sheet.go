package xlsb

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/opc"
)

const (
	maxRow = 1<<20 - 1 // the last row and column, from 0
	maxCol = 1<<14 - 1
)

func cellName(row, col int) string {
	var b [32]byte
	return string(strconv.AppendInt(append(b[:0], calc.ColumnName(col+1)...), int64(row+1), 10))
}

func (r rfx) valid() bool {
	return r.r1 >= 0 && r.r1 <= r.r2 && r.r2 <= maxRow && r.c1 >= 0 && r.c1 <= r.c2 && r.c2 <= maxCol
}

func (r rfx) String() string {
	if !r.valid() {
		return "A1"
	}
	if r.r1 == r.r2 && r.c1 == r.c2 {
		return cellName(r.r1, r.c1)
	}
	return cellName(r.r1, r.c1) + ":" + cellName(r.r2, r.c2)
}

// sqref reads an UncheckedSqRfX, returning the ranges and the first cell.
func (f *fields) sqref() (string, calc.Cell) {
	n := f.u32()
	if n > len(f.b)/16 {
		f.bad = true
		return "A1", calc.Cell{Row: 1, Column: 1}
	}
	var out []byte
	first := calc.Cell{Row: 1, Column: 1}
	for i := range n {
		r := f.rfx()
		if i == 0 && r.valid() {
			first = calc.Cell{Row: r.r1 + 1, Column: r.c1 + 1}
		}
		if i > 0 {
			out = append(out, ' ')
		}
		out = append(out, r.String()...)
	}
	return string(out), first
}

// color reads a BrtColor (2.4.337) as the attributes of a color element; it
// reports false for the absent colour, all zeros.
func (f *fields) color() ([]string, bool) {
	b := f.take(8)
	if f.bad || b[0] == 0 {
		return nil, false
	}
	var attrs []string
	switch b[0] >> 1 {
	case 0:
		attrs = []string{"auto", "1"}
	case 1:
		attrs = []string{"indexed", itoa(int(b[1]))}
	case 2:
		attrs = []string{"rgb", hexByte([]byte{b[7], b[4], b[5], b[6]})}
	case 3:
		attrs = []string{"theme", itoa(int(b[1]))}
	default:
		return nil, false
	}
	if tint := int16(uint16(b[2]) | uint16(b[3])<<8); tint != 0 {
		attrs = append(attrs, "tint", num(max(-1, float64(tint)/32767)))
	}
	return attrs, true
}

func (f *fields) colorElem(w *xmlWriter, name string) {
	if attrs, ok := f.color(); ok {
		w.empty(name, attrs...)
	}
}

// A group is the shared or array formula whose first cell is the key.
type group struct {
	shared bool
	si     int
}

type pendingCell struct {
	col, style       int
	typ, value       string
	hasValue, inline bool
	fAttrs           []string
	fText            string
	hasFormula       bool
	anchor           bool // the tokens point at this cell, and its group is to come
}

type sheetReader struct {
	im   *importer
	part string

	// The sections of the worksheet, joined in the order of the schema.
	sections map[string]*xmlWriter
	data     *xmlWriter
	groups   map[calc.Cell]group
	shared   int

	row             int // from 0, -1 before the first
	rowOpen, badRow bool
	cell            pendingCell
	pending         bool
	viewOpen        bool
	filter          filterReader
	cf              cfReader
	paneState       []string
}

var sheetOrder = []string{"sheetPr", "dimension", "sheetViews", "sheetFormatPr", "cols", "sheetData", "sheetProtection",
	"autoFilter", "mergeCells", "phoneticPr", "conditionalFormatting", "dataValidations", "hyperlinks", "printOptions",
	"pageMargins", "pageSetup", "headerFooter", "rowBreaks", "colBreaks", "drawing", "legacyDrawing", "legacyDrawingHF",
	"picture", "tableParts"}

func (s *sheetReader) section(name string) *xmlWriter {
	w := s.sections[name]
	if w == nil {
		w = &xmlWriter{}
		s.sections[name] = w
	}
	return w
}

// wrap puts the content of a section inside an element with a count.
func (s *sheetReader) wrap(out *xmlWriter, name string, count int, attrs ...string) {
	if count > 0 && s.sections[name] != nil {
		attrs = append(attrs, "count", itoa(count))
		out.open(name, attrs...)
		out.b = append(out.b, s.sections[name].b...)
		out.close(name)
	}
}

// nested reports whether a record opens or closes a block that is left out:
// future records, alternate content and custom views, whose records repeat
// those of the sheet itself.
func nested(typ int) int {
	switch typ {
	case 35, 37, 422, 653:
		return 1
	case 36, 38, 425, 654:
		return -1
	}
	return 0
}

func (im *importer) sheet(p *opc.Part, data []byte) ([]byte, error) {
	s := &sheetReader{im: im, part: p.Name(), sections: map[string]*xmlWriter{},
		// The XML of the cells is longer than their records.
		data:   &xmlWriter{b: make([]byte, 0, 2*len(data))},
		groups: map[calc.Cell]group{}, row: -1}
	counts := map[string]int{}
	depth, ended := 0, false
	err := im.records(p.Name(), data, func(typ int, f *fields) error {
		if d := nested(typ); d != 0 {
			depth += d
			return nil
		}
		if depth > 0 {
			return nil
		}
		switch {
		case typ == rtRowHdr:
			s.rowHeader(f)
			return nil
		case typ <= rtFmlaError && typ >= rtCellBlank || typ == rtCellRString:
			return s.readCell(typ, f)
		}
		switch typ {
		case rtShrFmla, rtArrFmla:
			s.groupFormula(typ, f)
		case rtTable:
			s.dataTable(f)
		case rtEndSheetData:
			s.endRow()
		case rtEndSheet:
			ended = true
		case rtWsProp:
			s.properties(f)
		case rtWsDim:
			if r := f.rfx(); r.valid() {
				s.section("dimension").empty("dimension", "ref", r.String())
			}
		case rtBeginWsView, rtPane, rtSel, rtEndWsView:
			s.view(typ, f)
		case rtWsFmtInfo:
			s.formatProperties(f)
		case rtColInfo:
			c1, c2 := f.u32(), f.u32()
			width, style, flags := f.u32(), f.u32(), f.u16()
			if f.bad || c1 > c2 || c2 > maxCol {
				im.defect("xlsb.cell-column-invalid", s.part, "a column setting is outside the sheet")
				return nil
			}
			counts["cols"]++
			s.section("cols").empty("col", "min", itoa(c1+1), "max", itoa(c2+1), "width", num(float64(width)/256),
				"style", opt(style, 0), "hidden", flag(flags&1 != 0), "customWidth", flag(flags&2 != 0),
				"bestFit", flag(flags&4 != 0), "phonetic", flag(flags&8 != 0), "outlineLevel", opt(flags>>8&7, 0),
				"collapsed", flag(flags&0x1000 != 0))
		case rtSheetProtection:
			s.protection(f)
		case rtBeginAFilter, rtBeginFltColumn, rtEndFltColumn, rtBeginFilters, rtEndFilters, rtFilter, rtTop10Filter,
			rtBeginCustomFlts, rtEndCustomFlts, rtCustomFilter, rtEndAFilter:
			s.filter.record(s.section("autoFilter"), typ, f)
		case rtMergeCell:
			if r := f.rfx(); r.valid() {
				counts["mergeCells"]++
				s.section("mergeCells").empty("mergeCell", "ref", r.String())
			}
		case rtPhoneticInfo:
			font, kind, align := f.u32(), f.u32(), f.u32()
			s.section("phoneticPr").empty("phoneticPr", "fontId", itoa(font), "type", nameAt(phoneticTypes, kind),
				"alignment", nameAt(phoneticAlign, align))
		case rtBeginCF, rtBeginCFRule, rtCFVO, rtColor, rtBeginIconSet, rtEndIconSet, rtBeginDatabar, rtEndDatabar,
			rtBeginColorScale, rtEndColorScale, rtEndCFRule, rtEndCF:
			s.cf.record(s, s.section("conditionalFormatting"), typ, f)
		case rtDVal:
			if s.validation(f) {
				counts["dataValidations"]++
			}
		case rtHLink:
			r := f.rfx()
			rel, location, tooltip, display := f.nullable(), f.wide(), f.wide(), f.wide()
			if !f.bad && r.valid() {
				counts["hyperlinks"]++
				s.section("hyperlinks").empty("hyperlink", "ref", r.String(), "r:id", rel, "location", location,
					"tooltip", tooltip, "display", display)
			}
		case rtPrintOptions:
			bits := f.u16()
			s.section("printOptions").empty("printOptions", "horizontalCentered", flag(bits&1 != 0),
				"verticalCentered", flag(bits&2 != 0), "headings", flag(bits&4 != 0), "gridLines", flag(bits&8 != 0))
		case rtMargins:
			attrs := []string{}
			for _, name := range [...]string{"left", "right", "top", "bottom", "header", "footer"} {
				attrs = append(attrs, name, num(f.f64()))
			}
			s.section("pageMargins").empty("pageMargins", attrs...)
		case rtPageSetup:
			s.pageSetup(f)
		case rtBeginHeadFoot:
			s.headerFooter(f)
		case rtBeginRwBrk, rtBeginColBrk:
			name := "rowBreaks"
			if typ == rtBeginColBrk {
				name = "colBreaks"
			}
			s.paneState = []string{name}
		case rtBrk:
			if len(s.paneState) == 1 {
				name := s.paneState[0]
				at, from, to, manual, pivot := f.u32(), f.u32(), f.u32(), f.flag32(), f.flag32()
				counts[name]++
				s.section(name).empty("brk", "id", itoa(at), "min", opt(from, 0), "max", opt(to, 0), "man", flag(manual),
					"pt", flag(pivot))
			}
		case rtDrawing:
			s.section("drawing").empty("drawing", "r:id", f.wide())
		case rtLegacyDrawing:
			s.section("legacyDrawing").empty("legacyDrawing", "r:id", f.wide())
		case rtLegacyDrawingHF:
			s.section("legacyDrawingHF").empty("legacyDrawingHF", "r:id", f.wide())
		case rtBkHim:
			s.section("picture").empty("picture", "r:id", f.wide())
		case rtListPart:
			counts["tableParts"]++
			s.section("tableParts").empty("tablePart", "r:id", f.wide())
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.endRow()
	if s.viewOpen {
		s.section("sheetViews").close("sheetView")
	}
	if !ended {
		im.defect("xlsb.record-truncated", s.part, "the worksheet does not end")
	}
	s.filter.end(s.section("autoFilter"))
	s.cf.end(s.section("conditionalFormatting"))

	out := newXML("worksheet")
	for _, name := range sheetOrder {
		switch name {
		case "sheetData":
			out.open("sheetData")
			out.b = append(out.b, s.data.b...)
			out.close("sheetData")
		case "sheetViews":
			if w := s.sections[name]; w != nil {
				out.open(name)
				out.b = append(out.b, w.b...)
				out.close(name)
			}
		case "cols", "mergeCells", "dataValidations", "tableParts", "hyperlinks", "rowBreaks", "colBreaks":
			switch name {
			case "cols", "hyperlinks":
				if w := s.sections[name]; w != nil {
					out.open(name)
					out.b = append(out.b, w.b...)
					out.close(name)
				}
			case "rowBreaks", "colBreaks":
				s.wrap(out, name, counts[name], "manualBreakCount", itoa(counts[name]))
			default:
				s.wrap(out, name, counts[name])
			}
		default:
			if w := s.sections[name]; w != nil {
				out.b = append(out.b, w.b...)
			}
		}
	}
	out.close("worksheet")
	return out.b, nil
}

func (s *sheetReader) rowHeader(f *fields) {
	s.endRow()
	row, style, height, flags, phonetic := f.u32(), f.u32(), f.u16(), f.u16(), f.u8()
	s.badRow = f.bad || row > maxRow || row <= s.row
	if s.badRow {
		s.im.defect("xlsb.row-invalid", s.part, "a row is out of order or outside the sheet")
		return
	}
	s.row, s.rowOpen = row, true
	custom := flags&0x2000 != 0
	ht := ""
	if custom {
		ht = num(float64(height) / 20)
	}
	s.data.open("row", "r", itoa(row+1), "s", opt(style, 0), "customFormat", flag(flags&0x4000 != 0), "ht", ht,
		"hidden", flag(flags&0x1000 != 0), "customHeight", flag(custom), "outlineLevel", opt(flags>>8&7, 0),
		"collapsed", flag(flags&0x800 != 0), "thickTop", flag(flags&1 != 0), "thickBot", flag(flags&2 != 0),
		"ph", flag(phonetic&1 != 0))
}

func (s *sheetReader) endRow() {
	s.flush()
	if s.rowOpen {
		s.data.close("row")
		s.rowOpen = false
	}
}

func errorText(b byte) string {
	if e, ok := tokens.ErrorOf(b); ok {
		return e.String()
	}
	return "#VALUE!"
}

func rkNumber(v uint32) float64 {
	var f float64
	if v&2 != 0 {
		f = float64(int32(v) >> 2)
	} else {
		f = math.Float64frombits(uint64(v&^3) << 32)
	}
	if v&1 != 0 {
		f /= 100
	}
	return f
}

func (s *sheetReader) readCell(typ int, f *fields) error {
	s.flush()
	if s.badRow {
		return nil
	}
	if !s.rowOpen {
		s.im.defect("xlsb.row-invalid", s.part, "a cell stands outside any row")
		return nil
	}
	col, style := f.u32(), f.u32()&0xFFFFFF
	if f.bad {
		return nil
	}
	if col > maxCol {
		s.im.defect("xlsb.cell-column-invalid", s.part, "a cell is outside the sheet")
		return nil
	}
	if s.im.cells++; s.im.cells > s.im.lim.MaxCells {
		return limits.Exceeded("MaxCells", int64(s.im.lim.MaxCells), diag.Location{Part: s.part})
	}
	c := pendingCell{col: col, style: style}
	set := func(typ, value string) { c.typ, c.value, c.hasValue = typ, value, true }
	switch typ {
	case rtCellRk:
		set("", num(rkNumber(uint32(f.u32()))))
	case rtCellError, rtFmlaError:
		set("e", errorText(byte(f.u8())))
	case rtCellBool, rtFmlaBool:
		set("b", bit(f.u8() != 0))
	case rtCellReal, rtFmlaNum:
		v := f.f64()
		if math.IsNaN(v) || math.IsInf(v, 0) {
			set("e", "#NUM!")
		} else {
			set("", num(v))
		}
	case rtCellSt:
		c.typ, c.value, c.hasValue, c.inline = "inlineStr", f.wide(), true, true
	case rtFmlaString:
		set("str", f.wide())
	case rtCellIsst:
		i := f.u32()
		if i >= s.im.strings {
			s.im.defect("xlsb.shared-string-missing", s.part, "a cell names a shared string that does not exist")
		} else {
			set("s", itoa(i))
		}
	case rtCellRString:
		w := &xmlWriter{}
		s.im.richString(w, f)
		c.typ, c.value, c.hasValue, c.inline = "inlineStr", string(w.b), true, true
		c.fAttrs = []string{"rich"}
	}
	if f.bad {
		return nil
	}
	if typ >= rtFmlaString && typ <= rtFmlaError {
		flags := f.u16()
		rgce := f.take(f.u32())
		extra := f.take(f.u32())
		if f.bad {
			s.unreadable(col, "a formula is cut short")
		} else {
			s.cellFormula(&c, flags, rgce, extra)
			// An empty string still to be calculated is no value yet.
			if typ == rtFmlaString && c.value == "" && flags&2 != 0 {
				c.typ, c.hasValue = "", false
			}
		}
	}
	s.cell, s.pending = c, true
	return nil
}

func (s *sheetReader) unreadable(col int, why string) {
	if len(s.im.defects) < s.im.lim.MaxDefects {
		s.im.defects = append(s.im.defects, diag.Defect{Code: "xlsb.formula-unreadable", Severity: diag.Dropped,
			Message: why, Location: diag.Location{Part: s.part, Cell: cellName(max(s.row, 0), col)}})
	}
}

func (s *sheetReader) cellFormula(c *pendingCell, flags int, rgce, extra []byte) {
	if flags&2 != 0 {
		c.fAttrs = []string{"ca", "1"}
	}
	at := calc.Cell{Row: s.row + 1, Column: c.col + 1}
	if row, col, ok := tokens.ParseExp(tokens.XLSB, rgce, extra); ok {
		anchor := calc.Cell{Row: row, Column: col}
		if g, ok := s.groups[anchor]; ok {
			// The other cells of an array formula hold only values.
			if g.shared {
				c.hasFormula = true
				c.fAttrs = append(c.fAttrs, "t", "shared", "si", itoa(g.si))
			}
			return
		}
		if anchor == at {
			c.anchor = true
			return
		}
		s.unreadable(c.col, "a cell of a shared formula has no first cell")
		return
	}
	text, err := s.im.formula(rgce, extra, tokens.CellUse, at)
	if err != nil {
		s.unreadable(c.col, err.Error())
		return
	}
	if len(text) > s.im.lim.MaxFormulaLength {
		s.unreadable(c.col, "a formula is too long")
		return
	}
	c.fText, c.hasFormula = text, true
}

// groupFormula reads the BrtShrFmla or BrtArrFmla after the first cell of its
// range.
func (s *sheetReader) groupFormula(typ int, f *fields) {
	if !s.pending || !s.cell.anchor {
		return
	}
	r := f.rfx()
	if typ == rtArrFmla {
		if f.u8()&1 != 0 && len(s.cell.fAttrs) == 0 {
			s.cell.fAttrs = []string{"ca", "1"}
		}
	}
	rgce := f.take(f.u32())
	extra := f.take(f.u32())
	at := calc.Cell{Row: s.row + 1, Column: s.cell.col + 1}
	use := tokens.SharedUse
	if typ == rtArrFmla {
		use = tokens.ArrayUse
	}
	text, err := s.im.formula(rgce, extra, use, at)
	if err != nil || f.bad || !r.valid() || len(text) > s.im.lim.MaxFormulaLength {
		s.unreadable(s.cell.col, "a shared or array formula cannot be read")
		return
	}
	g := group{shared: typ == rtShrFmla}
	if g.shared {
		g.si = s.shared
		s.shared++
		s.cell.fAttrs = append(s.cell.fAttrs, "t", "shared", "ref", r.String(), "si", itoa(g.si))
	} else {
		s.cell.fAttrs = append(s.cell.fAttrs, "t", "array", "ref", r.String())
	}
	s.groups[at] = g
	s.cell.fText, s.cell.hasFormula = text, true
}

// dataTable reads a BrtTable (2.4.846), which follows the first cell of its
// range.
func (s *sheetReader) dataTable(f *fields) {
	r := f.rfx()
	r1, c1, r2, c2, flags := f.u32(), f.u32(), f.u32(), f.u32(), f.u8()
	if f.bad || !s.pending || !r.valid() || r1 > maxRow || r2 > maxRow || c1 > maxCol || c2 > maxCol {
		s.im.defect("xlsb.formula-unreadable", s.part, "a data table cannot be read")
		return
	}
	two := flags&2 != 0
	attrs := []string{"t", "dataTable", "ref", r.String(), "dt2D", flag(two), "dtr", flag(flags&1 != 0),
		"r1", cellName(r1, c1), "del1", flag(flags&4 != 0), "del2", flag(flags&8 != 0), "ca", flag(flags&16 != 0)}
	if two {
		attrs = append(attrs, "r2", cellName(r2, c2))
	}
	s.cell.fAttrs, s.cell.hasFormula, s.cell.fText = attrs, true, ""
}

func (s *sheetReader) flush() {
	if !s.pending {
		return
	}
	s.pending = false
	c := &s.cell
	if c.anchor && !c.hasFormula {
		s.unreadable(c.col, "a shared or array formula is missing")
	}
	rich := c.inline && len(c.fAttrs) > 0 && c.fAttrs[0] == "rich"
	if rich {
		c.fAttrs = c.fAttrs[1:]
	}
	w := s.data
	if !c.hasValue && !c.hasFormula {
		w.empty("c", "r", cellName(s.row, c.col), "s", opt(c.style, 0))
		return
	}
	w.open("c", "r", cellName(s.row, c.col), "s", opt(c.style, 0), "t", c.typ)
	if c.hasFormula {
		if c.fText == "" {
			w.empty("f", c.fAttrs...)
		} else {
			w.elem("f", c.fText, c.fAttrs...)
		}
	}
	switch {
	case rich:
		w.open("is")
		w.b = append(w.b, c.value...)
		w.close("is")
	case c.inline:
		w.open("is")
		w.elem("t", c.value)
		w.close("is")
	case c.hasValue:
		w.elem("v", c.value)
	}
	w.close("c")
}

func (s *sheetReader) properties(f *fields) {
	low := f.u16()
	bits := low | f.u8()<<16
	w := &xmlWriter{}
	color, hasColor := f.color()
	f.take(8) // the cell the panes are synchronised at
	code := f.wide()
	if f.bad {
		return
	}
	w.open("sheetPr", "codeName", code, "filterMode", flag(bits&0x10000 != 0), "syncHorizontal", flag(bits&0x1000 != 0),
		"syncVertical", flag(bits&0x2000 != 0), "transitionEvaluation", flag(bits&0x4000 != 0),
		"transitionEntry", flag(bits&0x8000 != 0))
	if hasColor && bits != 0 && color[0] != "auto" {
		w.empty("tabColor", color...)
	}
	below, right, symbols := bits&0x40 != 0, bits&0x80 != 0, bits&0x400 != 0
	if !below || !right || !symbols || bits&0x20 != 0 {
		w.empty("outlinePr", "applyStyles", flag(bits&0x20 != 0), "summaryBelow", bit(below), "summaryRight", bit(right),
			"showOutlineSymbols", bit(symbols))
	}
	if bits&0x100 != 0 || bits&1 == 0 {
		w.empty("pageSetUpPr", "autoPageBreaks", bit(bits&1 != 0), "fitToPage", flag(bits&0x100 != 0))
	}
	w.close("sheetPr")
	s.sections["sheetPr"] = w
}

func (s *sheetReader) view(typ int, f *fields) {
	w := s.section("sheetViews")
	// A damaged file may have the records of a view outside one.
	if typ == rtBeginWsView {
		if s.viewOpen {
			w.close("sheetView")
		}
		s.viewOpen = true
	} else if !s.viewOpen {
		return
	}
	switch typ {
	case rtBeginWsView:
		flags, view, top, left, icv := f.u16(), f.u32(), f.u32(), f.u32(), f.u8()
		f.take(3)
		zoom, normal, layoutZoom, pageZoom, book := f.u16(), f.u16(), f.u16(), f.u16(), f.u32()
		cell := ""
		if (top != 0 || left != 0) && top <= maxRow && left <= maxCol {
			cell = cellName(top, left)
		}
		off := func(mask int) string {
			if flags&mask == 0 {
				return "0"
			}
			return ""
		}
		colorID := ""
		if flags&0x200 == 0 {
			colorID = itoa(icv)
		}
		w.open("sheetView", "windowProtection", flag(flags&1 != 0), "showFormulas", flag(flags&2 != 0),
			"showGridLines", off(4), "showRowColHeaders", off(8), "showZeros", off(0x10),
			"rightToLeft", flag(flags&0x20 != 0), "tabSelected", flag(flags&0x40 != 0), "showRuler", off(0x80),
			"showOutlineSymbols", off(0x100), "defaultGridColor", off(0x200), "showWhiteSpace", off(0x400),
			"view", nameAt([]string{"", "pageBreakPreview", "pageLayout"}, view), "topLeftCell", cell, "colorId", colorID,
			"zoomScale", opt(zoom, 100), "zoomScaleNormal", opt(normal, 0),
			"zoomScaleSheetLayoutView", opt(layoutZoom, 0), "zoomScalePageLayoutView", opt(pageZoom, 0),
			"workbookViewId", itoa(book))
	case rtPane:
		x, y := f.f64(), f.f64()
		top, left, pane, flags := f.u32(), f.u32(), f.u32(), f.u8()
		state := ""
		switch {
		case flags&2 != 0:
			state = "frozen"
		case flags&1 != 0:
			state = "frozenSplit"
		}
		cell := ""
		if top <= maxRow && left <= maxCol {
			cell = cellName(top, left)
		}
		split := func(v float64) string {
			if v == 0 {
				return ""
			}
			return num(v)
		}
		w.empty("pane", "xSplit", split(x), "ySplit", split(y), "topLeftCell", cell,
			"activePane", nameAt(paneNames, pane), "state", state)
	case rtSel:
		pane, row, col, id := f.u32(), f.u32(), f.u32(), f.u32()
		sqref, _ := f.sqref()
		if !f.bad && row <= maxRow && col <= maxCol {
			w.empty("selection", "pane", nameAt(paneNames, pane), "activeCell", cellName(row, col),
				"activeCellId", opt(id, 0), "sqref", sqref)
		}
	case rtEndWsView:
		s.viewOpen = false
		w.close("sheetView")
	}
}

func (s *sheetReader) formatProperties(f *fields) {
	width, base, height, flags, rows, cols := f.u32(), f.u16(), f.u16(), f.u16(), f.u8(), f.u8()
	if f.bad {
		return
	}
	def := ""
	if width != 0xFFFFFFFF {
		def = num(float64(width) / 256)
	}
	s.section("sheetFormatPr").empty("sheetFormatPr", "baseColWidth", opt(base, 8), "defaultColWidth", def,
		"defaultRowHeight", num(float64(height)/20), "customHeight", flag(flags&1 != 0), "zeroHeight", flag(flags&2 != 0),
		"thickTop", flag(flags&4 != 0), "thickBottom", flag(flags&8 != 0), "outlineLevelRow", opt(rows, 0),
		"outlineLevelCol", opt(cols, 0))
}

// hash16 is a short password verifier as SpreadsheetML writes it.
func hash16(v int) string {
	if v == 0 {
		return ""
	}
	return hexByte([]byte{byte(v >> 8), byte(v)})
}

func (s *sheetReader) protection(f *fields) {
	password := f.u16()
	locked := f.flag32()
	attrs := []string{"password", hash16(password), "sheet", flag(locked)}
	for _, a := range sheetActions {
		forbidden := !f.flag32()
		// The permissions mean nothing on a sheet that is not locked.
		if locked && forbidden != a.forbidden {
			attrs = append(attrs, a.name, bit(forbidden))
		}
	}
	if !f.bad {
		s.section("sheetProtection").empty("sheetProtection", attrs...)
	}
}

func (s *sheetReader) pageSetup(f *fields) {
	paper, scale, hres, vres, copies, first, width, height := f.u32(), f.u32(), f.u32(), f.u32(), f.u32(), f.i32(), f.u32(), f.u32()
	bits := f.u16()
	rel := f.nullable()
	if f.bad {
		return
	}
	orientation := ""
	if bits&0x40 == 0 {
		orientation = "portrait"
		if bits&2 != 0 {
			orientation = "landscape"
		}
	}
	order, start := "", ""
	if bits&1 != 0 {
		order = "overThenDown"
	}
	if bits&0x80 != 0 {
		start = itoa(first)
	}
	comments := ""
	if bits&0x20 != 0 {
		comments = "asDisplayed"
		if bits&0x100 != 0 {
			comments = "atEnd"
		}
	}
	s.section("pageSetup").empty("pageSetup", "paperSize", opt(paper, 1), "scale", opt(scale, 100),
		"firstPageNumber", start, "fitToWidth", opt(width, 1), "fitToHeight", opt(height, 1), "pageOrder", order,
		"orientation", orientation, "blackAndWhite", flag(bits&8 != 0), "draft", flag(bits&0x10 != 0),
		"cellComments", comments, "useFirstPageNumber", flag(bits&0x80 != 0),
		"errors", nameAt([]string{"", "blank", "dash", "NA"}, bits>>9&3), "horizontalDpi", opt(hres, 600),
		"verticalDpi", opt(vres, 600), "copies", opt(copies, 1), "r:id", rel)
}

var headerNames = []string{"oddHeader", "oddFooter", "evenHeader", "evenFooter", "firstHeader", "firstFooter"}

func (s *sheetReader) headerFooter(f *fields) {
	bits := f.u16()
	w := &xmlWriter{}
	defaultOn := func(on bool) string {
		if on {
			return ""
		}
		return "0"
	}
	w.open("headerFooter", "differentOddEven", flag(bits&1 != 0), "differentFirst", flag(bits&2 != 0),
		"scaleWithDoc", defaultOn(bits&4 != 0), "alignWithMargins", defaultOn(bits&8 != 0))
	for _, name := range headerNames {
		if text := f.nullable(); text != "" {
			w.elem(name, text)
		}
	}
	w.close("headerFooter")
	if !f.bad {
		s.sections["headerFooter"] = w
	}
}

func (s *sheetReader) validation(f *fields) bool {
	flags := f.u32()
	sqref, first := f.sqref()
	titles := [4]string{f.nullable(), f.nullable(), f.nullable(), f.nullable()}
	var formulas [2]string
	for i := range formulas {
		rgce := f.take(f.u32())
		extra := f.take(f.u32())
		if f.bad || len(rgce) == 0 {
			continue
		}
		text, err := s.im.formula(rgce, extra, tokens.RuleUse, first)
		if err != nil {
			s.im.defect("xlsb.formula-unreadable", s.part, "a validation formula cannot be read: "+err.Error())
			continue
		}
		// The items of a list may be separated by NUL.
		formulas[i] = strings.ReplaceAll(text, "\x00", ",")
	}
	if f.bad {
		return false
	}
	operator := ""
	if op := flags >> 20 & 15; op > 0 {
		operator = nameAt(dvOperators, op)
	}
	kind := flags & 15
	typ := ""
	if kind > 0 {
		typ = nameAt(dvTypes, kind)
	}
	w := s.section("dataValidations")
	w.open("dataValidation", "type", typ, "errorStyle", nameAt([]string{"", "warning", "information"}, flags>>4&7),
		"imeMode", nameAt(imeModes, flags>>10&255), "operator", operator, "allowBlank", flag(flags&0x100 != 0),
		"showDropDown", flag(flags&0x200 != 0), "showInputMessage", flag(flags&0x40000 != 0),
		"showErrorMessage", flag(flags&0x80000 != 0), "errorTitle", titles[0], "error", titles[1],
		"promptTitle", titles[2], "prompt", titles[3], "sqref", sqref)
	for i, text := range formulas {
		if text != "" {
			w.elem("formula"+strconv.Itoa(i+1), text)
		}
	}
	w.close("dataValidation")
	return true
}

var imeModes = []string{"", "on", "off", "disabled", "", "hiragana", "fullKatakana", "halfKatakana", "fullAlpha",
	"halfAlpha", "fullHangul", "halfHangul"}
