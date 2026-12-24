package ods

import (
	"bytes"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/internal/origin"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

const (
	nsMain    = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	nsRel     = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	nsCalcext = "urn:org:documentfoundation:names:experimental:calc:xmlns:calcext:1.0"
)

// The bounds that keep a small file from describing an enormous workbook. A
// repeat count is not an allocation until it is checked against them.
const (
	maxCopies     = 2 << 20 // cells and rows that repeat another
	maxCopiedText = 256 << 20
	maxBlankArea  = 10_000 // formatted empty cells that are made at once
	maxRowRecords = 1 << 16
	maxItems      = 10_000 // comments, links, rules, names and pictures of a kind
	maxMerges     = 1 << 16
	maxSheets     = 10_000
	maxRects      = 8192 // ranges of one validation or conditional format
	maxTextSpaces = 1 << 20
	maxCellText   = 1 << 20
)

type rect struct{ r1, c1, r2, c2 int }

// area collects the cells something applies to as ranges.
type area struct {
	rects []rect
	full  bool // more ranges than are kept
}

func (a *area) add(r rect) {
	// Cells come row by row, so a range grows to the right and then down.
	if n := len(a.rects); n > 0 {
		l := &a.rects[n-1]
		if l.r1 == r.r1 && l.r2 == r.r2 && l.c2+1 == r.c1 {
			l.c2 = r.c2
			return
		}
	}
	for i := len(a.rects) - 1; i >= 0 && i >= len(a.rects)-64; i-- {
		l := &a.rects[i]
		if l.c1 == r.c1 && l.c2 == r.c2 && l.r2+1 == r.r1 {
			l.r2 = r.r2
			return
		}
	}
	if len(a.rects) == maxRects {
		a.full = true
		return
	}
	a.rects = append(a.rects, r)
}

func (a *area) ranges() []spreadsheet.Range {
	out := make([]spreadsheet.Range, len(a.rects))
	for i, r := range a.rects {
		out[i] = spreadsheet.Range{From: spreadsheet.Ref{Row: r.r1, Column: r.c1}, To: spreadsheet.Ref{Row: r.r2, Column: r.c2}}
	}
	return out
}

type link struct {
	at       spreadsheet.Ref
	url, loc string
}

type comment struct {
	at           spreadsheet.Ref
	author, text string
}

type picture struct {
	at      spreadsheet.Ref
	picture spreadsheet.Picture
}

// sheetState is what one table gives, besides its cells.
type sheetState struct {
	node   markup.Node
	name   string
	out    *spreadsheet.Sheet
	body   []byte
	cols   []column
	merges []rect
	links  []link
	notes  []comment
	pics   []picture
	charts []chartFrame

	validated map[string]*area
	styled    map[string]*area // cell styles that have maps

	rowOutline, colOutline int
	rowBreaks, colBreaks   []int // the rows and columns a page ends after
	titleRows, titleCols   [2]int
}

type column struct {
	min, max int
	width    float64 // characters, 0 for the default
	style    string  // default cell style
	hidden   bool
	outline  int
}

type reader struct {
	p      *odf.Package
	c      config
	set    *odf.StyleSet
	styles styleBook
	loss   diag.LossReport
	log    *diag.Log
	said   map[string]bool

	dates    numfmt.DateSystem
	nullDate time.Time

	renamed  map[string]string // table names, folded, to sheet names
	formulas map[string]parsedFormula

	cells, copies, items, spaces int
	copied                       int64
}

type parsedFormula struct {
	text string
	ok   bool
}

func (r *reader) lose(code, message string) {
	r.loss.Add("ods."+code, diag.Omitted, diag.Location{}, message)
}

func (r *reader) approximate(code, message string) {
	r.loss.Add("ods."+code, diag.Approximated, diag.Location{}, message)
}

func (r *reader) defect(code, message string) {
	// Once, however often the content asks for what is wrong.
	if r.said[code+message] {
		return
	}
	r.said[code+message] = true
	r.log.Add(diag.Defect{Code: "ods." + code, Severity: diag.Repaired, Message: message,
		Location: diag.Location{Part: odf.ContentPart}})
}

// item counts comments, links and the like, and reports whether another is kept.
func (r *reader) item() bool {
	if r.items++; r.items > maxItems {
		r.lose("too-many-objects", "comments, links, names and pictures past "+itoa(maxItems)+" are left out")
		return false
	}
	return true
}

// count takes n cells of the file's claim, all but the first of them copies.
func (r *reader) count(n, copies int) error {
	if r.cells += n; r.cells > r.c.lim.MaxCells || r.cells < 0 {
		return limits.Exceeded("MaxCells", int64(r.c.lim.MaxCells), diag.Location{Part: odf.ContentPart})
	}
	if r.copies += copies; r.copies > min(maxCopies, r.c.lim.MaxCells) || r.copies < 0 {
		return limits.Exceeded("MaxCells", int64(min(maxCopies, r.c.lim.MaxCells)), diag.Location{Part: odf.ContentPart})
	}
	return nil
}

func (r *reader) repeat(n markup.Node, local string) int {
	v, ok := n.Attr(odf.NSTable, local)
	if !ok {
		return 1
	}
	i, err := strconv.Atoi(v)
	if err != nil || i < 1 {
		// Larger than any sheet is still a positive integer.
		if err == nil || strings.Trim(v, "0123456789") != "" || strings.Trim(v, "0") == "" {
			r.defect("repeat", "a repeat count that is not a positive number is taken as one")
			return 1
		}
		return 1 << 30
	}
	return min(i, 1<<30)
}

func convert(p *odf.Package, c config) (*spreadsheet.Workbook, *diag.LossReport, error) {
	template := false
	switch p.MediaType() {
	case odf.MediaSpreadsheet:
	case odf.MediaSpreadsheetTemplate:
		template = true
	default:
		return nil, nil, diag.NewError(diag.ErrFormat, "ods.not-spreadsheet", diag.Location{},
			"not an OpenDocument spreadsheet: "+strconv.Quote(p.MediaType()))
	}
	r := &reader{p: p, c: c, log: diag.NewLog(c.lim.MaxDefects), said: map[string]bool{},
		renamed: map[string]string{}, formulas: map[string]parsedFormula{},
		nullDate: time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)}
	body, err := p.Body()
	if err != nil {
		return nil, nil, err
	}
	if !body.Is(odf.NSOffice, "spreadsheet") {
		return nil, nil, diag.NewError(diag.ErrFormat, "ods.not-spreadsheet", diag.Location{Part: odf.ContentPart},
			"the body is not a spreadsheet")
	}
	if r.set, err = p.Styles(); err != nil {
		return nil, nil, err
	}
	data, faces, err := readDataStyles(p)
	if err != nil {
		return nil, nil, err
	}

	var sheets []*sheetState
	for n := range body.Elements() {
		switch {
		case n.Is(odf.NSTable, "table"):
			if len(sheets) == min(maxSheets, c.lim.MaxParts) {
				return nil, nil, limits.Exceeded("MaxParts", int64(len(sheets)), diag.Location{Part: odf.ContentPart})
			}
			sheets = append(sheets, &sheetState{node: n, validated: map[string]*area{}, styled: map[string]*area{}})
		case n.Is(odf.NSTable, "calculation-settings"):
			if v := attr(n.Child(odf.NSTable, "null-date"), odf.NSTable, "date-value"); v != "" {
				if t, ok := parseDate(v); ok {
					r.nullDate = t
				}
			}
		case n.Is(odf.NSTable, "data-pilot-tables"):
			r.lose("pivot-tables", "pivot tables are left out; their cells are kept")
		case n.Is(odf.NSTable, "tracked-changes"):
			r.lose("tracked-changes", "the history of changes is left out")
		}
	}
	if len(sheets) == 0 {
		return nil, nil, diag.NewError(diag.ErrFormat, "ods.no-table", diag.Location{Part: odf.ContentPart},
			"the spreadsheet has no table")
	}
	switch y, m, d := r.nullDate.Date(); {
	case y == 1904 && m == 1 && d == 1:
		r.dates = numfmt.Date1904
	case y != 1899 || m != 12 || d != 30:
		r.approximate("null-date", "dates count from another day; the numbers of formulas over them may differ")
		r.nullDate = time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	}

	// Styles are collected in a workbook of their own, which the cells then
	// refer to by number.
	base := spreadsheet.New(spreadsheet.WithLimits(c.lim))
	if r.dates == numfmt.Date1904 {
		if err := base.SetDateSystem(numfmt.Date1904); err != nil {
			return nil, nil, err
		}
	}
	r.styles = styleBook{set: r.set, data: data, faces: faces, into: base.Styles(), base: base.Styles().Style(0),
		ids: map[string]int{}, variants: map[variant]int{}, named: map[string]string{}, lose: r.lose}
	r.styles.addNamed()

	r.sheetNames(sheets)
	if err := base.SheetAt(0).SetName(sheets[0].name); err != nil {
		return nil, nil, err
	}
	for _, s := range sheets[1:] {
		if _, err := base.AddSheet(s.name); err != nil {
			return nil, nil, err
		}
	}
	// The cells are written as markup, which keeps stored results beside their
	// formulas; what stands around them is added through the workbook.
	for _, s := range sheets {
		if err := r.table(s); err != nil {
			return nil, nil, err
		}
	}

	var first bytes.Buffer
	if _, err := base.WriteTo(&first); err != nil {
		return nil, nil, err
	}
	reopen := c.lim
	reopen.MaxPartSize, reopen.MaxXMLNodes = max(reopen.MaxPartSize, 1<<30), max(reopen.MaxXMLNodes, 64<<20)
	reopen.MaxExpansionRatio = max(reopen.MaxExpansionRatio, 1100)
	pkg, err := opc.OpenBytes(first.Bytes(), opc.WithLimits(reopen))
	if err != nil {
		return nil, nil, err
	}
	for i, s := range sheets {
		part := pkg.Part("/xl/worksheets/sheet" + itoa(i+1) + ".xml")
		if part == nil {
			return nil, nil, diag.NewError(diag.ErrInvalid, "ods.sheet-part", diag.Location{}, "a sheet has no part")
		}
		part.SetData(s.body)
		if err := relate(part, s.links); err != nil {
			return nil, nil, err
		}
	}
	var second bytes.Buffer
	if _, err := pkg.WriteTo(&second); err != nil {
		return nil, nil, err
	}
	defects := append(p.Defects(), r.log.Defects()...)
	wb, err := spreadsheet.OpenBytes(second.Bytes(), spreadsheet.WithLimits(reopen))
	if err != nil {
		return nil, nil, err
	}
	for i, s := range sheets {
		s.out = wb.SheetAt(i)
	}
	// Defects of the features are found while they are added.
	before := len(r.log.Defects())
	if err := r.features(wb, body, sheets); err != nil {
		return nil, nil, err
	}
	if template {
		if err := wb.SetFormat(format.XLTX); err != nil {
			return nil, nil, err
		}
	}
	defects = append(defects, r.log.Defects()[before:]...)
	if len(defects) > 0 {
		var saved bytes.Buffer
		if _, err := wb.WriteTo(&saved); err != nil {
			return nil, nil, err
		}
		if wb, err = spreadsheet.OpenBytes(saved.Bytes(), spreadsheet.WithLimits(reopen), spreadsheet.WithDefects(defects)); err != nil {
			return nil, nil, err
		}
	}
	*bridge.Origin(wb) = origin.Keep(p, &r.loss, len(defects))
	wb.SetEncryption(p.Protection())
	return wb, &r.loss, nil
}

func relate(part *opc.Part, links []link) error {
	ids := map[string]bool{}
	for _, l := range links {
		if l.url == "" {
			continue
		}
		if ids[l.url] {
			continue
		}
		ids[l.url] = true
		rels, err := part.Relationships()
		if err != nil {
			return err
		}
		rels.Set(opc.Relationship{ID: "rIdLink" + itoa(len(ids)), Type: nsRel + "/hyperlink", Target: l.url, External: true})
	}
	return nil
}

func fold(s string) string { return strings.Map(unicode.ToUpper, s) }

// sheetNames gives every table a name a workbook can hold.
func (r *reader) sheetNames(sheets []*sheetState) {
	taken := map[string]bool{}
	for i, s := range sheets {
		original := attr(s.node, odf.NSTable, "name")
		name := strings.Map(func(c rune) rune {
			if strings.ContainsRune(`[]:*?/\`, c) || c < 0x20 {
				return '_'
			}
			return c
		}, original)
		name = strings.Trim(name, "'")
		if name == "" {
			name = "Sheet" + itoa(i+1)
		}
		if u := []rune(name); len(u) > 31 {
			name = string(u[:31])
		}
		for n := 2; taken[fold(name)]; n++ {
			u, suffix := []rune(name), "_"+itoa(n)
			name = string(u[:min(len(u), 31-len(suffix))]) + suffix
		}
		taken[fold(name)] = true
		s.name = name
		if name != original {
			r.defect("sheet-name", "a table name that a workbook cannot hold is changed")
			if _, ok := r.renamed[fold(original)]; !ok {
				r.renamed[fold(original)] = name
			}
		}
	}
}

// tableState follows the rows and columns of one table.
type tableState struct {
	s        *sheetState
	x        strings.Builder
	row, col int // the next ones, from 1
	records  int // row elements written for repeats
}

// table reads one table into the markup of a worksheet.
func (r *reader) table(s *sheetState) error {
	t := &tableState{s: s, row: 1, col: 1}
	if err := r.columns(t, s.node, 0, false, 0); err != nil {
		return err
	}
	if err := r.rows(t, s.node, 0, false, 0); err != nil {
		return err
	}
	r.floating(s)
	var x strings.Builder
	x.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" + `<worksheet xmlns="` + nsMain +
		`" xmlns:r="` + nsRel + `">`)
	x.WriteString("<sheetFormatPr defaultRowHeight=\"15\"")
	if s.rowOutline > 0 {
		x.WriteString(` outlineLevelRow="` + itoa(s.rowOutline) + `"`)
	}
	if s.colOutline > 0 {
		x.WriteString(` outlineLevelCol="` + itoa(s.colOutline) + `"`)
	}
	x.WriteString("/>")
	if err := r.writeColumns(&x, s); err != nil {
		return err
	}
	x.WriteString("<sheetData>")
	// Rows that repeat make this long: it is held once, not once for each builder.
	x.Grow(t.x.Len() + 4096)
	x.WriteString(t.x.String())
	t.x.Reset()
	x.WriteString("</sheetData>")
	if len(s.merges) > 0 {
		x.WriteString(`<mergeCells count="` + itoa(len(s.merges)) + `">`)
		for _, m := range s.merges {
			x.WriteString(`<mergeCell ref="` + spreadsheet.ColumnName(m.c1) + itoa(m.r1) + ":" +
				spreadsheet.ColumnName(m.c2) + itoa(m.r2) + `"/>`)
		}
		x.WriteString("</mergeCells>")
	}
	if len(s.links) > 0 {
		x.WriteString("<hyperlinks>")
		ids := map[string]int{}
		for _, l := range s.links {
			x.WriteString(`<hyperlink ref="` + l.at.String() + `"`)
			if l.url != "" {
				id, ok := ids[l.url]
				if !ok {
					id = len(ids) + 1
					ids[l.url] = id
				}
				x.WriteString(` r:id="rIdLink` + itoa(id) + `"`)
			}
			if l.loc != "" {
				x.WriteString(` location="` + escape(l.loc) + `"`)
			}
			x.WriteString("/>")
		}
		x.WriteString("</hyperlinks>")
	}
	x.WriteString("</worksheet>")
	s.body = []byte(x.String())
	return nil
}

// columns walks the columns of a table and of its groups.
func (r *reader) columns(t *tableState, n markup.Node, level int, hidden bool, depth int) error {
	for c := range n.Elements() {
		switch {
		case c.Is(odf.NSTable, "table-column"):
			n := r.repeat(c, "number-columns-repeated")
			if t.col > spreadsheet.MaxColumns {
				continue
			}
			col := column{min: t.col, max: min(spreadsheet.MaxColumns, t.col+n-1), outline: min(level, 7)}
			t.col = col.max + 1
			if col.min > 1 && len(t.s.colBreaks) < maxItems && r.pageBreak("table-column", c) {
				t.s.colBreaks = append(t.s.colBreaks, col.min-1)
			}
			if v := attr(c, odf.NSTable, "default-cell-style-name"); v != "Default" {
				col.style = v
			}
			visibility := attr(c, odf.NSTable, "visibility")
			col.hidden = hidden || visibility == "collapse" || visibility == "filter"
			if st, ok := r.set.Find("table-column", attr(c, odf.NSTable, "style-name")); ok {
				if v, ok := r.set.Property(st, "table-column-properties", odf.NSStyle, "column-width"); ok {
					if points, ok := odf.ParseLength(v); ok && points > 0 {
						// ECMA-376 Part 1, 18.3.1.13: a digit of the standard font is
						// 7 pixels wide, and a pixel 0.75 points.
						pixels := int(min(points, 2000)*4/3 + 0.5)
						col.width = max(float64(min(pixels*256/7, 255*256))/256, 0.1)
					}
				}
			}
			t.s.cols = append(t.s.cols, col)
		case c.Is(odf.NSTable, "table-column-group"):
			if depth < 64 {
				closed := attr(c, odf.NSTable, "display") == "false"
				t.s.colOutline = max(t.s.colOutline, min(level+1, 7))
				if err := r.columns(t, c, level+1, hidden || closed, depth+1); err != nil {
					return err
				}
			}
		case c.Is(odf.NSTable, "table-header-columns"):
			from := t.col
			if err := r.columns(t, c, level, hidden, depth+1); err != nil {
				return err
			}
			if t.col > from {
				t.s.titleCols = [2]int{from, t.col - 1}
			}
		case c.Is(odf.NSTable, "table-columns"):
			if err := r.columns(t, c, level, hidden, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *reader) writeColumns(x *strings.Builder, s *sheetState) error {
	var out strings.Builder
	for _, c := range s.cols {
		style := 0
		if c.style != "" {
			id, ok, err := r.styles.id(c.style)
			if err != nil {
				return err
			}
			if !ok {
				r.defect("style-missing", "a style that is not defined is left out")
			}
			style = id
		}
		width := c.width
		// The standard width of a column that runs to the edge of the sheet
		// says nothing.
		if c.max == spreadsheet.MaxColumns && math.Abs(width-12.140625) < 0.2 {
			width = 0
		}
		if width == 0 && style == 0 && !c.hidden && c.outline == 0 {
			continue
		}
		out.WriteString(`<col min="` + itoa(c.min) + `" max="` + itoa(c.max) + `"`)
		if width != 0 {
			out.WriteString(` width="` + strconv.FormatFloat(width, 'f', -1, 64) + `" customWidth="1"`)
		} else {
			out.WriteString(` width="9.140625"`)
		}
		if style != 0 {
			out.WriteString(` style="` + itoa(style) + `"`)
		}
		if c.hidden {
			out.WriteString(` hidden="1"`)
		}
		if c.outline != 0 {
			out.WriteString(` outlineLevel="` + itoa(c.outline) + `"`)
		}
		out.WriteString("/>")
	}
	if out.Len() > 0 {
		x.WriteString("<cols>" + out.String() + "</cols>")
	}
	return nil
}

// columnStyle is the default cell style of a column.
func (s *sheetState) columnStyle(col int) (string, int) {
	i, found := slices.BinarySearchFunc(s.cols, col, func(c column, col int) int {
		switch {
		case c.max < col:
			return -1
		case c.min > col:
			return 1
		}
		return 0
	})
	if !found {
		return "", spreadsheet.MaxColumns
	}
	return s.cols[i].style, s.cols[i].max
}

func (r *reader) rows(t *tableState, n markup.Node, level int, hidden bool, depth int) error {
	for c := range n.Elements() {
		switch {
		case c.Is(odf.NSTable, "table-row"):
			if err := r.row(t, c, min(level, 7), hidden); err != nil {
				return err
			}
		case c.Is(odf.NSTable, "table-row-group"):
			if depth < 64 {
				closed := attr(c, odf.NSTable, "display") == "false"
				t.s.rowOutline = max(t.s.rowOutline, min(level+1, 7))
				if err := r.rows(t, c, level+1, hidden || closed, depth+1); err != nil {
					return err
				}
			}
		case c.Is(odf.NSTable, "table-header-rows"):
			from := t.row
			if err := r.rows(t, c, level, hidden, depth+1); err != nil {
				return err
			}
			if t.row > from {
				t.s.titleRows = [2]int{from, t.row - 1}
			}
		case c.Is(odf.NSTable, "table-rows"):
			if err := r.rows(t, c, level, hidden, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// cell is one cell element of a row, read once however often it repeats.
type cell struct {
	col, n int // first column and repeat

	style        int
	styleName    string
	kind         string // the t attribute
	value        string
	formula      string
	inline       string
	spanR, spanC int
	matR, matC   int
	validation   string
	dated        string // the number format a date or time without one takes
	note         *comment
	url, loc     string
	pictures     []markup.Node
}

func (c *cell) blank() bool {
	return c.value == "" && c.inline == "" && c.formula == "" && c.kind == ""
}

func (r *reader) row(t *tableState, n markup.Node, level int, hidden bool) error {
	if err := r.c.stop.Step(); err != nil {
		return err
	}
	times := r.repeat(n, "number-rows-repeated")
	first := t.row
	if first > spreadsheet.MaxRows {
		for c := range n.Elements() {
			if c.FirstElement() != (markup.Node{}) || attr(c, odf.NSTable, "formula") != "" || attr(c, odf.NSOffice, "value-type") != "" {
				r.defect("past-the-sheet", "rows past the last row of a sheet are left out")
				break
			}
		}
		return nil
	}
	claimed := times
	times = min(times, spreadsheet.MaxRows-first+1)
	t.row = first + times
	if first > 1 && len(t.s.rowBreaks) < maxItems && r.pageBreak("table-row", n) {
		t.s.rowBreaks = append(t.s.rowBreaks, first-1)
	}

	rowStyle := attr(n, odf.NSTable, "default-cell-style-name")
	if rowStyle == "Default" {
		rowStyle = ""
	}
	var cells []cell
	col := 1
	for c := range n.Elements() {
		if err := r.c.stop.Step(); err != nil {
			return err
		}
		covered := c.Is(odf.NSTable, "covered-table-cell")
		if !covered && !c.Is(odf.NSTable, "table-cell") {
			continue
		}
		repeat := r.repeat(c, "number-columns-repeated")
		if col > spreadsheet.MaxColumns {
			if !c.FirstElement().IsZero() || attr(c, odf.NSTable, "formula") != "" || attr(c, odf.NSOffice, "value-type") != "" {
				r.defect("past-the-sheet", "cells past the last column of a sheet are left out")
			}
			continue
		}
		repeat = min(repeat, spreadsheet.MaxColumns-col+1)
		out, err := r.cell(c)
		if err != nil {
			return err
		}
		out.col, out.n = col, repeat
		col += repeat
		cells = append(cells, out)
	}

	// What the row itself states.
	attrs, custom := "", false
	if st, ok := r.set.Find("table-row", attr(n, odf.NSTable, "style-name")); ok {
		height, _ := r.set.Property(st, "table-row-properties", odf.NSStyle, "row-height")
		optimal, _ := r.set.Property(st, "table-row-properties", odf.NSStyle, "use-optimal-row-height")
		if points, ok := odf.ParseLength(height); ok && points > 0 && optimal != "true" {
			attrs += ` ht="` + strconv.FormatFloat(math.Round(min(points, 409.5)*100)/100, 'f', -1, 64) + `" customHeight="1"`
			custom = true
		}
	}
	visibility := attr(n, odf.NSTable, "visibility")
	if hidden || visibility == "collapse" || visibility == "filter" {
		attrs += ` hidden="1"`
		custom = true
	}
	if level > 0 {
		attrs += ` outlineLevel="` + itoa(level) + `"`
		custom = true
	}

	// The cells that get a record, the same in every copy of the row.
	rowStyleID := 0
	if rowStyle != "" {
		id, _, err := r.styles.id(rowStyle)
		if err != nil {
			return err
		}
		if rowStyleID = id; id != 0 {
			attrs += ` s="` + itoa(id) + `" customFormat="1"`
			custom = true
		}
	}
	var records []cell
	width, size := 0, 0
	for i := range cells {
		c := &cells[i]
		name := c.styleName
		if name == "" {
			name = rowStyle
		}
		// A cell without a style of its own takes the row's, else the
		// column's (Part 3, 19.619).
		for from, to := c.col, c.col+c.n; from < to; {
			part := *c
			part.col, part.n = from, to-from
			use := name
			if use == "" {
				column, last := t.s.columnStyle(from)
				use, part.n = column, min(to, last+1)-from
			}
			from += part.n
			id, ok, err := r.styles.id(use)
			if err != nil {
				return err
			}
			if !ok {
				r.defect("style-missing", "a style that is not defined is left out")
			}
			if part.dated != "" && r.styles.into.Style(id).NumberFormat == "" {
				if id, err = r.styles.formatted(id, part.dated); err != nil {
					return err
				}
			}
			part.style = id
			r.mark(t.s, &part, use, rect{first, part.col, first + times - 1, part.col + part.n - 1})
			if part.blank() {
				implied := rowStyleID
				if implied == 0 {
					column, _ := t.s.columnStyle(part.col)
					implied, _, err = r.styles.id(column)
					if err != nil {
						return err
					}
				}
				if part.style == implied {
					continue
				}
				if int64(part.n)*int64(times) > maxBlankArea {
					r.approximate("large-formatting", "the formatting of a large empty area is left out")
					continue
				}
			}
			records = append(records, part)
			width += part.n
			size += part.n * (len(part.value) + len(part.inline) + len(part.formula))
		}
	}

	if len(records) == 0 {
		if !custom || first > spreadsheet.MaxRows {
			return nil
		}
		if times > maxRowRecords || t.records+times > maxRowRecords {
			if claimed > 0 {
				r.approximate("large-formatting", "the formatting of a large empty area is left out")
			}
			return nil
		}
		t.records += times
		for i := range times {
			t.x.WriteString(`<row r="` + itoa(first+i) + `"` + attrs + `/>`)
		}
		return nil
	}

	total := int64(width) * int64(times)
	if total > int64(r.c.lim.MaxCells) {
		return limits.Exceeded("MaxCells", int64(r.c.lim.MaxCells), diag.Location{Part: odf.ContentPart})
	}
	// Every cell element of the file pays for one cell; the rest are copies.
	if err := r.count(int(total), int(total)-len(records)); err != nil {
		return err
	}
	if r.copied += int64(size) * int64(times); r.copied > min(maxCopiedText, r.c.lim.MaxPartSize) {
		return limits.Exceeded("MaxPartSize", min(maxCopiedText, r.c.lim.MaxPartSize), diag.Location{Part: odf.ContentPart})
	}
	for i := range times {
		number := itoa(first + i)
		t.x.WriteString(`<row r="` + number + `"` + attrs + `>`)
		for _, c := range records {
			for k := range c.n {
				writeCell(&t.x, spreadsheet.ColumnName(c.col+k)+number, &c)
			}
		}
		t.x.WriteString("</row>")
	}
	return nil
}

func writeCell(x *strings.Builder, ref string, c *cell) {
	x.WriteString(`<c r="` + ref + `"`)
	if c.style != 0 {
		x.WriteString(` s="` + itoa(c.style) + `"`)
	}
	if c.kind != "" {
		x.WriteString(` t="` + c.kind + `"`)
	}
	x.WriteString(">")
	if c.formula != "" {
		x.WriteString("<f")
		if c.matR > 0 {
			col := 0
			for _, l := range ref {
				if l < 'A' {
					break
				}
				col = col*26 + int(l-'A') + 1
			}
			row, _ := strconv.Atoi(strings.TrimLeft(ref, "ABCDEFGHIJKLMNOPQRSTUVWXYZ"))
			x.WriteString(` t="array" ref="` + ref + ":" + spreadsheet.ColumnName(min(spreadsheet.MaxColumns, col+c.matC-1)) +
				itoa(min(spreadsheet.MaxRows, row+c.matR-1)) + `"`)
		}
		x.WriteString(">" + escape(c.formula) + "</f>")
	}
	if c.value != "" || c.kind == "str" {
		x.WriteString("<v>" + c.value + "</v>")
	}
	if c.inline != "" {
		x.WriteString("<is>" + c.inline + "</is>")
	}
	x.WriteString("</c>")
}

// mark notes what a run of cells takes part in besides its values.
func (r *reader) mark(s *sheetState, c *cell, style string, at rect) {
	if c.validation != "" {
		a := s.validated[c.validation]
		if a == nil {
			a = &area{}
			s.validated[c.validation] = a
		}
		a.add(at)
	}
	if style != "" {
		if st, ok := r.set.Find(cellFamily, style); ok && !st.Node.Child(odf.NSStyle, "map").IsZero() {
			a := s.styled[style]
			if a == nil {
				a = &area{}
				s.styled[style] = a
			}
			a.add(at)
		}
	}
	from := spreadsheet.Ref{Row: at.r1, Column: at.c1}
	if (c.spanR > 1 || c.spanC > 1) && len(s.merges) < maxMerges {
		s.merges = append(s.merges, rect{at.r1, at.c1, min(spreadsheet.MaxRows, at.r1+max(c.spanR, 1)-1),
			min(spreadsheet.MaxColumns, at.c1+max(c.spanC, 1)-1)})
		// Spanning cells that repeat would overlap each other.
		c.spanR, c.spanC = 0, 0
	}
	// A comment, a link and a picture are given to the first of repeated cells.
	if c.note != nil && r.item() {
		note := *c.note
		note.at = from
		s.notes = append(s.notes, note)
		c.note = nil
	}
	if (c.url != "" || c.loc != "") && r.item() {
		s.links = append(s.links, link{from, c.url, c.loc})
		c.url, c.loc = "", ""
	}
	for _, frame := range c.pictures {
		r.picture(s, frame, from)
	}
	c.pictures = nil
}

func (r *reader) cell(n markup.Node) (cell, error) {
	var c cell
	c.styleName = attr(n, odf.NSTable, "style-name")
	if c.styleName == "Default" {
		c.styleName = ""
	}
	c.validation = attr(n, odf.NSTable, "content-validation-name")
	span := func(local string) int {
		if _, ok := n.Attr(odf.NSTable, local); !ok {
			return 0
		}
		return r.repeat(n, local)
	}
	c.spanR, c.spanC = span("number-rows-spanned"), span("number-columns-spanned")
	c.matR, c.matC = span("number-matrix-rows-spanned"), span("number-matrix-columns-spanned")
	if c.matR > 0 || c.matC > 0 {
		c.matR, c.matC = max(c.matR, 1), max(c.matC, 1)
	}

	var paragraphs []markup.Node
	for e := range n.Elements() {
		switch {
		case e.Is(odf.NSText, "p"), e.Is(odf.NSText, "h"):
			paragraphs = append(paragraphs, e)
		case e.Is(odf.NSOffice, "annotation"):
			c.note = r.annotation(e)
		case e.Is(odf.NSDraw, "frame"):
			c.pictures = append(c.pictures, e)
		case e.NamespaceURI() == odf.NSDraw:
			r.lose("shapes", "drawn shapes are left out")
		case e.Is(odf.NSTable, "detective"):
		case e.Is(odf.NSTable, "cell-range-source"):
			r.lose("external-links", "links to other documents are left out; their cells are kept")
		}
	}
	text, runs, err := r.text(paragraphs, &c)
	if err != nil {
		return c, err
	}

	formulaText := attr(n, odf.NSTable, "formula")
	kind := attr(n, odf.NSOffice, "value-type")
	asString := func(s string) {
		if utf8.RuneCountInString(s) > 32767 {
			u := []rune(s)
			s = string(u[:32767])
			r.approximate("long-text", "text past 32767 characters is cut off")
		}
		if formulaText != "" {
			c.kind, c.value = "str", xstring(s)
			return
		}
		c.kind, c.inline = "inlineStr", textElement(s)
	}
	number := func(v float64, ok bool) {
		if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
			r.defect("bad-value", "a value that cannot be read is kept as text")
			asString(text)
			return
		}
		c.value = strconv.FormatFloat(v, 'g', -1, 64)
	}
	// dated gives a cell without a date or time format one, so that it shows
	// as what it is.
	dated := ""
	if attr(n, nsCalcext, "value-type") == "error" {
		c.kind, c.value = "e", errorValue(text)
		if strings.EqualFold(strings.TrimPrefix(strings.TrimPrefix(formulaText, "of:"), "="), c.value) {
			formulaText = "" // a constant error
		}
	} else {
		switch kind {
		case "float", "percentage", "currency":
			v, err := strconv.ParseFloat(attr(n, odf.NSOffice, "value"), 64)
			number(v, err == nil)
			if kind == "percentage" && err == nil {
				dated = "0.00%"
			}
		case "date":
			t, ok := parseDate(attr(n, odf.NSOffice, "date-value"))
			number(float64(t.Unix()-r.nullDate.Unix())/86400+float64(t.Nanosecond())/86400e9, ok)
			if ok {
				dated = "yyyy-mm-dd"
				if t.Hour() != 0 || t.Minute() != 0 || t.Second() != 0 {
					dated = "yyyy-mm-dd hh:mm:ss"
				}
			}
		case "time":
			v, ok := parseDuration(attr(n, odf.NSOffice, "time-value"))
			number(v, ok)
			if ok {
				dated = "hh:mm:ss"
				if v >= 1 || v < 0 {
					dated = "[h]:mm:ss"
				}
			}
		case "boolean":
			switch attr(n, odf.NSOffice, "boolean-value") {
			case "true":
				c.kind, c.value = "b", "1"
			case "false":
				c.kind, c.value = "b", "0"
			default:
				r.defect("bad-value", "a value that cannot be read is kept as text")
				asString(text)
			}
		case "string", "void", "":
			if v, ok := n.Attr(odf.NSOffice, "string-value"); ok {
				asString(v)
			} else if kind == "string" || len(paragraphs) > 0 && text != "" {
				if len(runs) > 0 && formulaText == "" {
					c.kind, c.inline = "inlineStr", runs
				} else {
					asString(text)
				}
			}
		default:
			r.defect("bad-value", "a value of an unknown type is kept as text")
			asString(text)
		}
	}
	if formulaText != "" {
		f := r.formula(formulaText)
		if f.ok {
			c.formula = f.text
		} else if c.kind == "str" {
			// Without its formula the result is a constant.
			c.kind, c.inline, c.value = "inlineStr", textElement(text), ""
		}
	}
	if !c.blank() {
		c.dated = dated
	}
	return c, nil
}

func errorValue(text string) string {
	for _, e := range [...]string{"#NULL!", "#DIV/0!", "#VALUE!", "#REF!", "#NAME?", "#NUM!", "#N/A", "#SPILL!", "#CALC!"} {
		if strings.EqualFold(text, e) {
			return e
		}
	}
	return "#VALUE!"
}

// formula translates a stored formula into the form a workbook holds.
func (r *reader) formula(text string) parsedFormula {
	if f, ok := r.formulas[text]; ok {
		return f
	}
	var out parsedFormula
	f, err := r.parseFormula(text)
	switch {
	case err != nil:
		r.lose("formulas", "formulas that cannot be read are left out; their results are kept")
		r.defect("bad-formula", "a formula that cannot be read is left out")
	default:
		out = parsedFormula{f.Format(calc.Stored()), true}
	}
	r.formulas[text] = out
	return out
}

// parseFormula reads a formula with the namespace prefix that names its
// syntax (Part 3, 19.642).
func (r *reader) parseFormula(text string) (*calc.Formula, error) {
	if len(text) > r.c.lim.MaxFormulaLength {
		return nil, &diag.LimitError{Limit: "MaxFormulaLength", Max: int64(r.c.lim.MaxFormulaLength)}
	}
	var f *calc.Formula
	var err error
	prefix, rest, found := strings.Cut(text, ":=")
	if !found || strings.Trim(prefix, "abcdefghijklmnopqrstuvwxyz") != "" {
		prefix, rest = "of", text
	}
	switch prefix {
	case "of":
		f, err = calc.ParseOpenFormula(rest, calc.WithMaxDepth(r.c.lim.MaxFormulaDepth))
	case "msoxl":
		f, err = calc.Parse(rest, calc.WithMaxDepth(r.c.lim.MaxFormulaDepth))
	default:
		err = diag.ErrUnsupported
	}
	if err != nil {
		return nil, err
	}
	if len(r.renamed) > 0 {
		calc.Walk(f.Root, func(n calc.Node) bool {
			if ref, ok := n.(*calc.RefNode); ok {
				if to, ok := r.renamed[fold(ref.Sheet.First)]; ok {
					ref.Sheet.First = to
				}
				if to, ok := r.renamed[fold(ref.Sheet.Last)]; ok {
					ref.Sheet.Last = to
				}
			}
			return true
		})
	}
	return f, nil
}

func (r *reader) annotation(n markup.Node) *comment {
	var lines []string
	c := &comment{}
	var walk func(markup.Node, int)
	walk = func(n markup.Node, depth int) {
		for e := range n.Elements() {
			switch {
			case e.Is(odf.NSDC, "creator"):
				c.author = e.Text()
			case e.Is(odf.NSText, "p"):
				text, _, err := r.text([]markup.Node{e}, nil)
				if err == nil {
					lines = append(lines, text)
				}
			case e.Is(odf.NSText, "list"), e.Is(odf.NSText, "list-item"):
				if depth < 32 {
					walk(e, depth+1)
				}
			}
		}
	}
	walk(n, 0)
	c.text = strings.Join(lines, "\n")
	return c
}

// run is text with one set of text styles.
type run struct {
	text   strings.Builder
	styles []string
}

// text reads paragraphs, white space as Part 3, 6.1.2 says. runs is the rich
// text of them, "" when all of it looks alike.
func (r *reader) text(paragraphs []markup.Node, c *cell) (text, runs string, err error) {
	var all strings.Builder
	var list []*run
	var styles []string
	rich := false
	space := true // white space at the start of a paragraph is nothing
	pending := false
	add := func(s string) {
		all.WriteString(s)
		if len(list) == 0 || !slices.Equal(list[len(list)-1].styles, styles) {
			list = append(list, &run{styles: slices.Clone(styles)})
		}
		list[len(list)-1].text.WriteString(s)
	}
	flush := func() {
		if pending {
			add(" ")
			pending = false
		}
	}
	var walk func(n markup.Node, depth int)
	walk = func(n markup.Node, depth int) {
		for e := n.FirstChild(); !e.IsZero() && err == nil; e = e.Next() {
			if all.Len() > maxCellText {
				return
			}
			switch e.Kind() {
			case markup.TextNode, markup.CDATANode:
				for _, ch := range e.Text() {
					if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
						if !space {
							pending, space = true, true
						}
						continue
					}
					flush()
					add(string(ch))
					space = false
				}
			case markup.ElementNode:
				switch {
				case e.Is(odf.NSText, "s"):
					n := 1
					if v := attr(e, odf.NSText, "c"); v != "" {
						n, _ = strconv.Atoi(v)
					}
					n = max(0, min(n, maxTextSpaces+1))
					if r.spaces += n; r.spaces > maxTextSpaces {
						err = limits.Exceeded("MaxPartSize", maxTextSpaces, diag.Location{Part: odf.ContentPart})
						return
					}
					flush()
					add(strings.Repeat(" ", n))
					space = false
				case e.Is(odf.NSText, "tab"):
					flush()
					add("\t")
					space = false
				case e.Is(odf.NSText, "line-break"):
					flush()
					add("\n")
					space = false
				case e.Is(odf.NSOffice, "annotation"), e.Is(odf.NSText, "note"):
				case depth >= 64:
				case e.Is(odf.NSText, "span"):
					styles = append(styles, attr(e, odf.NSText, "style-name"))
					walk(e, depth+1)
					styles = styles[:len(styles)-1]
					rich = true
				case e.Is(odf.NSText, "a"):
					if href := attr(e, odf.NSXLink, "href"); c != nil && c.url == "" && c.loc == "" && href != "" {
						if to, internal := strings.CutPrefix(href, "#"); internal {
							c.loc = location(to)
						} else if len(href) <= 2048 {
							c.url = href
						}
					}
					walk(e, depth+1)
				default:
					walk(e, depth+1)
				}
			}
		}
	}
	for i, p := range paragraphs {
		if i > 0 {
			add("\n")
		}
		space, pending = true, false
		walk(p, 0)
	}
	if err != nil {
		return "", "", err
	}
	text = all.String()
	if !rich || c == nil || len(list) > 256 {
		return text, "", nil
	}
	var x strings.Builder
	styled := false
	for _, run := range list {
		x.WriteString("<r>")
		if len(run.styles) > 0 {
			var chain []odf.Style
			for i := len(run.styles) - 1; i >= 0; i-- {
				if st, ok := r.set.Find("text", run.styles[i]); ok {
					ch, _ := r.set.Chain(st)
					chain = append(chain, ch...)
				}
			}
			if len(chain) > 0 {
				if st, ok := r.set.Find(cellFamily, c.styleName); ok {
					chain = append(chain, r.styles.chain(st)...)
				}
				f := r.styles.base.Font
				r.styles.font(chain, &f)
				writeRunFont(&x, f)
				styled = true
			}
		}
		x.WriteString(textElement(run.text.String()) + "</r>")
	}
	if !styled {
		return text, "", nil
	}
	return text, x.String(), nil
}

// location turns the target of a link inside the document, "Sheet.A1", into
// the form a workbook writes.
func location(s string) string {
	if a := parseAddress(s); a.valid {
		return strings.ReplaceAll(a.formula(a.sheet), "$", "")
	}
	return s
}

func writeRunFont(x *strings.Builder, f spreadsheet.Font) {
	x.WriteString("<rPr>")
	if f.Bold {
		x.WriteString("<b/>")
	}
	if f.Italic {
		x.WriteString("<i/>")
	}
	if f.Strike {
		x.WriteString("<strike/>")
	}
	if f.Underline == "double" {
		x.WriteString(`<u val="double"/>`)
	} else if f.Underline != "" {
		x.WriteString("<u/>")
	}
	if f.VertAlign != "" {
		x.WriteString(`<vertAlign val="` + f.VertAlign + `"/>`)
	}
	if f.SizePoints > 0 {
		x.WriteString(`<sz val="` + strconv.FormatFloat(f.SizePoints, 'f', -1, 64) + `"/>`)
	}
	switch f.Color.Kind {
	case spreadsheet.RGB(0).Kind:
		x.WriteString(`<color rgb="` + strings.ToUpper(hex8(f.Color.Value)) + `"/>`)
	case spreadsheet.Theme(1, 0).Kind:
		x.WriteString(`<color theme="` + itoa(int(f.Color.Value)) + `"/>`)
	}
	if f.Name != "" {
		x.WriteString(`<rFont val="` + escape(f.Name) + `"/>`)
	}
	x.WriteString("</rPr>")
}

func hex8(v uint32) string {
	s := strconv.FormatUint(uint64(v), 16)
	return strings.Repeat("0", max(0, 8-len(s))) + s
}

func textElement(s string) string { return `<t xml:space="preserve">` + xstring(s) + "</t>" }

// xstring escapes text for a string of SpreadsheetML, which writes what XML
// cannot hold as _xHHHH_ (ECMA-376 Part 1, 22.9.2.19).
func xstring(s string) string {
	var b strings.Builder
	for i, r := range s {
		switch {
		case r == '_' && len(s) >= i+7 && s[i+1] == 'x' && s[i+6] == '_' && strings.Trim(s[i+2:i+6], "0123456789abcdefABCDEF") == "":
			b.WriteString("_x005F_")
		case r < 0x20 && r != '\t' && r != '\n' || r == 0xFFFE || r == 0xFFFF:
			h := strconv.FormatInt(int64(r), 16)
			b.WriteString("_x" + strings.ToUpper(strings.Repeat("0", 4-len(h))+h) + "_")
		default:
			b.WriteRune(r)
		}
	}
	return markup.Escape(b.String())
}

// escape writes a value from a file into XML, dropping what XML cannot hold.
func escape(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	return markup.Escape(s)
}

func parseDate(s string) (time.Time, bool) {
	for _, layout := range [...]string{"2006-01-02T15:04:05.999999999", "2006-01-02",
		"2006-01-02T15:04:05.999999999Z07:00", "2006-01-02Z07:00"} {
		if t, err := time.Parse(layout, s); err == nil {
			// The zone does not move the value: a sheet has no zones.
			return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC), true
		}
	}
	return time.Time{}, false
}

// parseDuration reads an XML Schema duration without years and months as days.
func parseDuration(s string) (float64, bool) {
	sign := 1.0
	if rest, ok := strings.CutPrefix(s, "-"); ok {
		sign, s = -1, rest
	}
	s, ok := strings.CutPrefix(s, "P")
	if !ok || s == "" || s == "T" {
		return 0, false
	}
	days, timePart := 0.0, false
	for s != "" {
		if rest, ok := strings.CutPrefix(s, "T"); ok && !timePart {
			timePart, s = true, rest
			continue
		}
		i := 0
		for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
			i++
		}
		if i == len(s) {
			return 0, false
		}
		v, err := strconv.ParseFloat(s[:i], 64)
		if err != nil {
			return 0, false
		}
		switch {
		case s[i] == 'D' && !timePart:
			days += v
		case s[i] == 'H' && timePart:
			days += v / 24
		case s[i] == 'M' && timePart:
			days += v / 1440
		case s[i] == 'S' && timePart:
			days += v / 86400
		default:
			return 0, false
		}
		s = s[i+1:]
	}
	return sign * days, true
}

func itoa(n int) string { return strconv.Itoa(n) }

func attr(n markup.Node, space, local string) string {
	v, _ := n.Attr(space, local)
	return v
}
