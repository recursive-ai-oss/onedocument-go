package biff

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func parseTime(layout, text string) (numfmt.DateTime, error) {
	t, err := time.Parse(layout, text)
	return numfmt.DateTime{Year: t.Year(), Month: t.Month(), Day: t.Day(), Hour: t.Hour(), Minute: t.Minute(),
		Second: t.Second(), Millisecond: t.Nanosecond() / 1e6}, err
}

var (
	paneNames = []string{"bottomRight", "topRight", "bottomLeft", "topLeft"}
	// What the sheet protection forbids when the attribute is absent.
	forbiddenByDefault = map[string]bool{"formatCells": true, "formatColumns": true, "formatRows": true,
		"insertColumns": true, "insertRows": true, "insertHyperlinks": true, "deleteColumns": true, "deleteRows": true,
		"sort": true, "autoFilter": true, "pivotTables": true}
	writtenElements = []string{"sheetPr", "dimension", "sheetViews", "sheetFormatPr", "cols", "sheetData",
		"sheetProtection", "autoFilter", "mergeCells", "phoneticPr", "conditionalFormatting", "dataValidations",
		"hyperlinks", "printOptions", "pageMargins", "pageSetup", "headerFooter", "rowBreaks", "colBreaks", "drawing",
		"legacyDrawing", "tableParts", "ignoredErrors"}
)

// sheet writes the substream of a sheet.
func (e *exporter) sheet(index int, s *outSheet) error {
	r := &s.stream
	if s.root.IsZero() {
		bofRecord(r, 0x0010)
		e.windowRecord(r, markup.Node{}, index)
		r.put(recEOF, nil)
		return nil
	}
	root := s.root
	for c := range root.Elements() {
		if isSheetElement(c, c.LocalName()) && slices.Contains(writtenElements, c.LocalName()) {
			continue
		}
		if c.LocalName() == "extLst" {
			e.lose("xls.extension", s.name, "", "extensions of the sheet, such as sparklines and newer conditional formats, are not written")
		} else {
			e.lose("xls."+strings.ToLower(c.LocalName()), s.name, "", "the sheet's "+c.LocalName()+" is not written")
		}
	}

	// The cells first: they say what range is used.
	w := &sheetWriter{e: e, s: s, name: s.name, out: &records{}, cols: children(child(root, "cols"), "col"),
		shared: map[int]*writeGroup{}, arrays: map[[2]int]writeGroup{}, rowStyles: map[int]int{}}
	slices.SortStableFunc(w.cols, func(a, b markup.Node) int { return attrInt(a, "min", 0) - attrInt(b, "min", 0) })
	rows, err := w.rows()
	if err != nil {
		return err
	}
	bounds, used, err := w.sheetData(rows)
	if err != nil {
		return err
	}

	bofRecord(r, 0x0010)
	e.calcRecords(r)
	properties := child(root, "sheetPr")
	options := child(root, "printOptions")
	r.word(recPrintRowCol, boolInt(attrBool(options, "headings", false)))
	r.word(recPrintGrid, boolInt(attrBool(options, "gridLines", false)))
	r.word(recGridSet, 1)
	rowLevels, colLevels := 0, 0
	for _, x := range rows {
		if !x.node.IsZero() {
			rowLevels = max(rowLevels, min(attrInt(x.node, "outlineLevel", 0), 7))
		}
	}
	for _, c := range w.cols {
		colLevels = max(colLevels, min(attrInt(c, "outlineLevel", 0), 7))
	}
	if rowLevels > 0 {
		rowLevels++
	}
	if colLevels > 0 {
		colLevels++
	}
	r.word(recGuts, 0, 0, rowLevels, colLevels)
	format := child(root, "sheetFormatPr")
	heightFlags := 0
	if attrBool(format, "customHeight", false) {
		heightFlags |= 1
	}
	if attrBool(format, "zeroHeight", false) {
		heightFlags |= 2
	}
	r.word(recDefaultRowHeight, heightFlags, defaultRowHeight(root))
	wsBool := 0x04C1
	if attrBool(child(properties, "pageSetUpPr"), "fitToPage", false) {
		wsBool |= 0x100
	}
	outline := child(properties, "outlinePr")
	if !attrBool(outline, "summaryBelow", true) {
		wsBool &^= 0x40
	}
	if !attrBool(outline, "summaryRight", true) {
		wsBool &^= 0x80
	}
	r.word(recWsBool, wsBool)
	e.printRecords(r, s)
	e.protectionRecords(r, s)
	r.word(recDefColWidth, min(max(attrInt(format, "baseColWidth", 8), 0), 255))
	if v := attr(format, "defaultColWidth"); v != "" {
		r.word(recStandardWidth, int(math.Round(max(0, min(attrFloat(format, "defaultColWidth", 8.43), 255))*256)))
	}
	e.columns(r, w)
	e.autoFilter(r, s)
	var dim body
	if used {
		dim.u32(bounds.r1, bounds.r2+1)
		dim.u16(bounds.c1, bounds.c2+1, 0)
	} else {
		dim.zero(14)
	}
	r.put(recDimensions, dim)
	*r = append(*r, *w.out...)
	if err := e.drawing(s); err != nil {
		return err
	}
	e.drawingRecords(r, s)
	e.windowRecord(r, root, index)
	e.merges(r, s)
	e.conditionalFormats(r, s)
	e.hyperlinks(r, s)
	e.validations(r, s)
	if tab := child(properties, "tabColor"); !tab.IsZero() {
		if n := e.styles.color(colorOf(tab), 0x7F); n >= 8 && n < 64 {
			var b body
			b.u16(recSheetExt, 0)
			b.zero(8)
			b.u32(0x14, n)
			r.put(recSheetExt, b)
		}
	}
	e.permissions(r, s)
	e.tableRecords(r, index)
	r.put(recEOF, nil)
	return nil
}

// calcRecords writes the calculation settings, which each sheet holds.
func (e *exporter) calcRecords(r *records) {
	pr := child(e.book, "calcPr")
	mode := 1
	switch attr(pr, "calcMode") {
	case "manual":
		mode = 0
	case "autoNoTable":
		mode = 2
	}
	r.word(recCalcMode, mode)
	r.word(recCalcCount, min(max(attrInt(pr, "iterateCount", 100), 1), 32767))
	r.word(recCalcRefMode, boolInt(attr(pr, "refMode") != "R1C1"))
	r.word(recCalcIter, boolInt(attrBool(pr, "iterate", false)))
	var b body
	b.f64(attrFloat(pr, "iterateDelta", 0.001))
	r.put(recCalcDelta, b)
	r.word(recSaveRecalc, boolInt(attrBool(pr, "calcOnSave", true)))
}

func (e *exporter) printRecords(r *records, s *outSheet) {
	root := s.root
	for _, k := range []struct {
		name string
		typ  uint16
		last int
	}{{"rowBreaks", recHBreaks, maxCol}, {"colBreaks", recVBreaks, maxRow}} {
		limit := maxRow
		if k.typ == recVBreaks {
			limit = maxCol
		}
		var b body
		n := 0
		for _, brk := range children(child(root, k.name), "brk") {
			if id := attrInt(brk, "id", 0); id > 0 && id <= limit && n < 1026 {
				b.u16(id, 0, k.last)
				n++
			}
		}
		if n > 0 {
			var head body
			head.u16(n)
			r.put(k.typ, append(head, b...))
		}
	}
	header := child(root, "headerFooter")
	for _, k := range []struct {
		name string
		typ  uint16
	}{{"oddHeader", recHeader}, {"oddFooter", recFooter}} {
		var b body
		if text := unescape(child(header, k.name).Text()); text != "" {
			b.long(string(utf16.Decode(units(text, 255))))
		}
		r.put(k.typ, b)
	}
	for _, name := range []string{"evenHeader", "evenFooter", "firstHeader", "firstFooter"} {
		if child(header, name).Text() != "" {
			e.lose("xls.header-footer", s.name, "", "the headers of first and even pages are not written")
			break
		}
	}
	options := child(root, "printOptions")
	r.word(recHCenter, boolInt(attrBool(options, "horizontalCentered", false)))
	r.word(recVCenter, boolInt(attrBool(options, "verticalCentered", false)))
	margins, setup := child(root, "pageMargins"), child(root, "pageSetup")
	if !margins.IsZero() {
		for i, k := range []struct {
			name string
			def  float64
		}{{"left", 0.75}, {"right", 0.75}, {"top", 1}, {"bottom", 1}} {
			var b body
			b.f64(attrFloat(margins, k.name, k.def))
			r.put(recLeftMargin+uint16(i), b)
		}
	}
	if margins.IsZero() && setup.IsZero() {
		return
	}
	flags := 0
	if attr(setup, "pageOrder") == "overThenDown" {
		flags |= 1
	}
	switch attr(setup, "orientation") {
	case "landscape":
	case "portrait":
		flags |= 2
	default:
		flags |= 0x40
	}
	if setup.IsZero() {
		flags |= 4 // the printer's settings are not set
	}
	if attrBool(setup, "blackAndWhite", false) {
		flags |= 8
	}
	if attrBool(setup, "draft", false) {
		flags |= 0x10
	}
	switch attr(setup, "cellComments") {
	case "asDisplayed":
		flags |= 0x20
	case "atEnd":
		flags |= 0x220
	}
	if attrBool(setup, "useFirstPageNumber", false) {
		flags |= 0x80
	}
	flags |= max(0, slices.Index([]string{"displayed", "blank", "dash", "NA"}, attr(setup, "errors"))) << 10
	var b body
	b.u16(attrInt(setup, "paperSize", 1), attrInt(setup, "scale", 100), attrInt(setup, "firstPageNumber", 1),
		attrInt(setup, "fitToWidth", 1), attrInt(setup, "fitToHeight", 1), flags, attrInt(setup, "horizontalDpi", 600),
		attrInt(setup, "verticalDpi", 600))
	b.f64(attrFloat(margins, "header", 0.5), attrFloat(margins, "footer", 0.5))
	b.u16(attrInt(setup, "copies", 1))
	r.put(recSetup, b)
}

func hashOf(n markup.Node, name string) int {
	v, _ := strconv.ParseUint(attr(n, name), 16, 16)
	return int(v)
}

func (e *exporter) protectionRecords(r *records, s *outSheet) {
	p := child(s.root, "sheetProtection")
	if !attrBool(p, "sheet", false) {
		return
	}
	if attr(p, "hashValue") != "" {
		e.lose("xls.protection-hash", s.name, "", "the sheet's hashed password is not written")
	}
	r.word(recProtect, 1)
	if attrBool(p, "scenarios", false) {
		r.word(recScenarioProtect, 1)
	}
	if attrBool(p, "objects", false) {
		r.word(recObjProtect, 1)
	}
	if hash := hashOf(p, "password"); hash != 0 {
		r.word(recPassword, hash)
	}
}

// permissions writes what a protected sheet allows ([MS-XLS] 2.4.112).
func (e *exporter) permissions(r *records, s *outSheet) {
	p := child(s.root, "sheetProtection")
	if !attrBool(p, "sheet", false) {
		return
	}
	allowed := 0
	for i, name := range append([]string{"objects", "scenarios"}, protectionActions...) {
		if !attrBool(p, name, forbiddenByDefault[name]) {
			allowed |= 1 << i
		}
	}
	var b body
	b.u16(recFeatHdr, 0)
	b.zero(8)
	b.u16(2)
	b.u8(1)
	b.u32(-1, allowed)
	r.put(recFeatHdr, b)
}

func (e *exporter) columns(r *records, w *sheetWriter) {
	for _, c := range w.cols {
		first, last := attrInt(c, "min", 1)-1, attrInt(c, "max", 1)-1
		if first < 0 || first > maxCol || last < first {
			continue
		}
		last = min(last, maxCol)
		flags := attrInt(c, "outlineLevel", 0) & 7 << 8
		for _, f := range []struct {
			name string
			mask int
		}{{"hidden", 1}, {"customWidth", 2}, {"bestFit", 4}, {"phonetic", 8}, {"collapsed", 0x1000}} {
			if attrBool(c, f.name, false) {
				flags |= f.mask
			}
		}
		var b body
		b.u16(first, last, int(math.Round(max(0, min(attrFloat(c, "width", 9.140625), 255))*256)),
			e.styles.cellXF(attrInt(c, "style", 0)), flags, 0)
		r.put(recColInfo, b)
	}
}

var filterSigns = []string{"", "lessThan", "equal", "lessThanOrEqual", "greaterThan", "notEqual", "greaterThanOrEqual"}

func (e *exporter) autoFilter(r *records, s *outSheet) {
	n := child(s.root, "autoFilter")
	a, ok := parseArea(attr(n, "ref"))
	if !ok {
		return
	}
	if a, ok = a.clip(); !ok {
		return
	}
	r.word(recAutoFilterInfo, a.c2-a.c1+1)
	for _, b := range e.filterColumns(n, s.name) {
		r.put(recAutoFilter, b)
	}
}

// filterColumns gives the data of an AutoFilter record ([MS-XLS] 2.4.6) for
// each column of a filter that the format can express.
func (e *exporter) filterColumns(n markup.Node, sheet string) []body {
	lose := func(what string) { e.lose("xls.filter", sheet, "", what+" is not written") }
	var list []body
	for c := range n.Elements() {
		if !isSheetElement(c, "filterColumn") {
			lose("the filter's " + c.LocalName())
			continue
		}
		type doper struct {
			kind, sign int
			number     float64
			text       []uint16
			value      int
		}
		var d []doper
		flags, ok := 0, true
		operand := func(sign int, text string) doper {
			if v, err := strconv.ParseFloat(text, 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
				return doper{kind: 4, sign: sign, number: v}
			}
			switch strings.ToUpper(text) {
			case "TRUE", "FALSE":
				return doper{kind: 8, sign: sign, value: boolInt(strings.EqualFold(text, "TRUE"))}
			}
			if strings.HasPrefix(text, "#") {
				if code := errorCode(text); code != 0x0F || text == "#VALUE!" {
					return doper{kind: 8, sign: sign, value: int(code) | 1<<8}
				}
			}
			return doper{kind: 6, sign: sign, text: units(text, 255)}
		}
		for f := range c.Elements() {
			switch f.LocalName() {
			case "filters":
				values := 0
				for x := range f.Elements() {
					if !isSheetElement(x, "filter") {
						lose("a date filter")
						continue
					}
					values++
					d = append(d, operand(2, unescape(attr(x, "val"))))
				}
				if attrBool(f, "blank", false) {
					d = append(d, doper{kind: 0x0C, sign: 2})
				}
				if len(d) > 2 {
					lose("a filter of more than two values")
					ok = false
				}
				flags |= 1 // either
			case "customFilters":
				for _, x := range children(f, "customFilter") {
					sign := max(1, slices.Index(filterSigns, attr(x, "operator")))
					if attr(x, "operator") == "" {
						sign = 2
					}
					text := unescape(attr(x, "val"))
					if sign == 5 && text == " " {
						d = append(d, doper{kind: 0x0E, sign: sign})
						continue
					}
					d = append(d, operand(sign, text))
				}
				if !attrBool(f, "and", false) && len(d) > 1 {
					flags |= 1
				}
			case "top10":
				flags |= 0x10 | min(max(int(attrFloat(f, "val", 10)), 0), 500)<<7
				if attrBool(f, "top", true) {
					flags |= 0x20
				}
				if attrBool(f, "percent", false) {
					flags |= 0x40
				}
			default:
				lose("a " + f.LocalName())
				ok = false
			}
		}
		if !ok || len(d) == 0 && flags&0x10 == 0 {
			continue
		}
		for len(d) < 2 {
			d = append(d, doper{})
		}
		var b, strs body
		b.u16(attrInt(c, "colId", 0), 0)
		for i, x := range d[:2] {
			if x.kind == 6 && x.sign == 2 && !strings.ContainsAny(string(utf16.Decode(x.text)), "*?") {
				flags |= 4 << i
			}
			b.u8(x.kind, x.sign)
			switch x.kind {
			case 4:
				b.f64(x.number)
			case 6:
				b.u32(0)
				b.u8(len(x.text), 0, 0, 0)
				strs.flagged(x.text)
			case 8:
				b.u8(x.value, x.value>>8, 0, 0, 0, 0, 0, 0)
			default:
				b.zero(8)
			}
		}
		le.PutUint16(b[2:], uint16(flags))
		b.bytes(strs)
		list = append(list, b)
	}
	return list
}

// windowRecord writes Window2, the zoom, the panes and the selection.
func (e *exporter) windowRecord(r *records, root markup.Node, index int) {
	var v markup.Node
	if views := children(child(root, "sheetViews"), "sheetView"); len(views) > 0 {
		v = views[0]
	}
	flags := 0
	for _, f := range []struct {
		name string
		def  bool
		mask int
	}{{"showFormulas", false, 1}, {"showGridLines", true, 2}, {"showRowColHeaders", true, 4}, {"showZeros", true, 0x10},
		{"defaultGridColor", true, 0x20}, {"rightToLeft", false, 0x40}, {"showOutlineSymbols", true, 0x80}} {
		if attrBool(v, f.name, f.def) {
			flags |= f.mask
		}
	}
	active := 0
	if views := children(child(e.book, "bookViews"), "workbookView"); len(views) > 0 {
		active = attrInt(views[0], "activeTab", 0)
	}
	if attrBool(v, "tabSelected", false) || index == active {
		flags |= 0x200
	}
	if index == active {
		flags |= 0x400
	}
	if attr(v, "view") == "pageBreakPreview" {
		flags |= 0x800
	}
	pane := child(v, "pane")
	state := attr(pane, "state")
	if state == "frozen" {
		flags |= 0x108
	} else if state == "frozenSplit" {
		flags |= 8
	}
	cell := func(ref string) (int, int) {
		if a, ok := parseArea(ref); ok {
			return min(a.r1, maxRow), min(a.c1, maxCol)
		}
		return 0, 0
	}
	top, left := cell(attr(v, "topLeftCell"))
	var b body
	b.u16(flags, top, left, 64, 0, 0, attrInt(v, "zoomScaleNormal", 0), 0, 0)
	r.put(recWindow2, b)
	if z := attrInt(v, "zoomScale", 100); z != 100 && z >= 10 && z <= 400 {
		r.word(recScl, z, 100)
	}
	if !pane.IsZero() {
		top, left := cell(attr(pane, "topLeftCell"))
		var b body
		b.u16(int(attrFloat(pane, "xSplit", 0)), int(attrFloat(pane, "ySplit", 0)), top, left)
		b.u8(max(0, slices.Index(paneNames, cmpOr(attr(pane, "activePane"), "topLeft"))), 0)
		r.put(recPane, b)
	}
	selections := children(v, "selection")
	for _, s := range selections {
		row, col := cell(attr(s, "activeCell"))
		ranges := strings.Fields(attr(s, "sqref"))
		var list []area
		for _, x := range ranges {
			if a, ok := parseArea(x); ok {
				if a, ok = a.clip(); ok && len(list) < 1000 {
					list = append(list, a)
				}
			}
		}
		if len(list) == 0 {
			list = []area{{row, row, col, col}}
		}
		var b body
		b.u8(max(0, slices.Index(paneNames, cmpOr(attr(s, "pane"), "topLeft"))))
		b.u16(row, col, min(attrInt(s, "activeCellId", 0), len(list)-1), len(list))
		for _, a := range list {
			b.u16(a.r1, a.r2)
			b.u8(a.c1, a.c2)
		}
		r.put(recSelection, b)
	}
	if len(selections) == 0 {
		r.put(recSelection, []byte{3, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0})
	}
}

// ranges reads a list of ranges, cut to the grid.
func (e *exporter) ranges(sheet, list string) []area {
	var out []area
	lost := false
	for _, x := range strings.Fields(list) {
		a, ok := parseArea(x)
		if !ok {
			continue
		}
		c, ok := a.clip()
		lost = lost || c != a || !ok
		if ok && len(out) < 1000 {
			out = append(out, c)
		}
	}
	if lost {
		e.lose("xls.grid", sheet, "", "ranges are cut at row 65,536 and column IV")
	}
	return out
}

func (b *body) sqref(list []area) {
	b.u16(len(list))
	for _, a := range list {
		b.ref8(a)
	}
}

func boundsOf(list []area) area {
	out := list[0]
	for _, a := range list[1:] {
		out = area{min(out.r1, a.r1), max(out.r2, a.r2), min(out.c1, a.c1), max(out.c2, a.c2)}
	}
	return out
}

func (e *exporter) merges(r *records, s *outSheet) {
	var list []area
	for _, m := range children(child(s.root, "mergeCells"), "mergeCell") {
		if a, ok := parseArea(attr(m, "ref")); ok {
			if c, ok := a.clip(); ok && c == a {
				list = append(list, a)
			} else {
				e.lose("xls.grid", s.name, "", "a merged range past the grid is not written")
			}
		}
	}
	for len(list) > 0 {
		n := min(len(list), 1026)
		var b body
		b.sqref(list[:n])
		r.put(recMergeCells, b)
		list = list[n:]
	}
}

func (e *exporter) hyperlinks(r *records, s *outSheet) {
	links := children(child(s.root, "hyperlinks"), "hyperlink")
	if len(links) == 0 {
		return
	}
	rels, err := s.part.Relationships()
	if err != nil {
		e.lose("xls.hyperlink", s.name, "", "hyperlinks are not written: "+err.Error())
		return
	}
	for _, h := range links {
		a, ok := parseArea(attr(h, "ref"))
		if ok {
			a, ok = a.clip()
		}
		if !ok {
			e.lose("xls.hyperlink", s.name, "", "a hyperlink past the grid is not written")
			continue
		}
		target := ""
		if id := relID(h); id != "" {
			if rel, ok := rels.ByID(id); ok {
				target = rel.Target
			}
		}
		location := unescape(attr(h, "location"))
		if target == "" && location == "" {
			continue
		}
		display := unescape(attr(h, "display"))
		var b body
		b.ref8(a)
		b.bytes(hyperlinkObject(display, target, location))
		r.put(recHLink, b)
		if tip := unescape(attr(h, "tooltip")); tip != "" {
			var b body
			b.u16(recHLinkTooltip)
			b.ref8(a)
			for _, c := range append(units(tip, 255), 0) {
				b.u16(int(c))
			}
			r.put(recHLinkTooltip, b)
		}
	}
}

// ruleTokens encodes a formula of a conditional format or validation, which
// reads as it does in the first cell of its ranges.
func (e *exporter) ruleTokens(text string, at area) ([]byte, []byte, error) {
	return e.tokens(unescape(text), tokens.RuleUse, at.r1, at.c1)
}

var (
	textRules     = []string{"containsText", "notContainsText", "beginsWith", "endsWith"}
	blankRules    = []string{"containsBlanks", "notContainsBlanks", "containsErrors", "notContainsErrors"}
	cfvoKinds     = []string{"", "num", "min", "max", "percent", "percentile", "", "formula"}
	cfTimePeriods = []struct {
		name                string
		template, parameter int
	}{{"today", 0x0F, 0}, {"tomorrow", 0x10, 6}, {"yesterday", 0x11, 1}, {"last7Days", 0x12, 2}, {"lastMonth", 0x13, 5},
		{"nextMonth", 0x14, 8}, {"thisWeek", 0x15, 3}, {"nextWeek", 0x16, 7}, {"lastWeek", 0x17, 4}, {"thisMonth", 0x18, 9}}
)

// conditionalFormats writes CondFmt and CF records for groups of rules that
// compare or evaluate a formula, and the CondFmt12 and CF12 records of Excel
// 2007 for the others ([MS-XLS] 2.4.42 to 2.4.57).
func (e *exporter) conditionalFormats(r *records, s *outSheet) {
	id := 0
	for _, n := range children(s.root, "conditionalFormatting") {
		list := e.ranges(s.name, attr(n, "sqref"))
		rules := children(n, "cfRule")
		if len(list) == 0 || len(rules) == 0 {
			continue
		}
		slices.SortStableFunc(rules, func(a, b markup.Node) int { return attrInt(a, "priority", 1) - attrInt(b, "priority", 1) })
		plain := len(rules) <= 3 && !slices.ContainsFunc(rules, func(rule markup.Node) bool {
			kind := attr(rule, "type")
			return kind != "cellIs" && kind != "expression" || attrBool(rule, "stopIfTrue", false)
		})
		var out []body
		for _, rule := range rules {
			if b, ok := e.rule(s, rule, list[0], plain); ok {
				out = append(out, b)
			}
		}
		if len(out) == 0 {
			continue
		}
		id++
		bounds := boundsOf(list)
		var head body
		typ, rule := uint16(recCondFmt), uint16(recCF)
		if !plain {
			typ, rule = recCondFmt12, recCF12
			head.u16(recCondFmt12, 1)
			head.ref8(bounds)
		}
		head.u16(len(out), id<<1|1)
		head.ref8(bounds)
		head.sqref(list)
		r.put(typ, head)
		for _, b := range out {
			if !plain {
				var full body
				full.u16(recCF12, 1)
				full.ref8(bounds)
				b = append(full, b...)
			}
			r.put(rule, b)
		}
	}
}

// rule is the data of a CF record, or of a CF12 record after its header.
func (e *exporter) rule(s *outSheet, rule markup.Node, at area, plain bool) (body, bool) {
	kind := attr(rule, "type")
	ct, operator, template := 2, 0, 1
	params := make(body, 16)
	switch kind {
	case "cellIs":
		ct, operator, template = 1, max(1, slices.Index(operators, attr(rule, "operator"))), 0
	case "expression":
	case "colorScale":
		ct, template = 3, 2
	case "dataBar":
		ct, template = 4, 3
	case "iconSet":
		ct, template = 6, 4
	case "top10":
		ct, template = 5, 5
		if !attrBool(rule, "bottom", false) {
			params[0] |= 1
		}
		if attrBool(rule, "percent", false) {
			params[0] |= 2
		}
		le.PutUint16(params[1:], uint16(attrInt(rule, "rank", 10)))
	case "uniqueValues":
		template = 7
	case "duplicateValues":
		template = 0x1B
	case "containsText", "notContainsText", "beginsWith", "endsWith":
		template = 8
		le.PutUint16(params, uint16(slices.Index(textRules, kind)))
	case "containsBlanks", "notContainsBlanks", "containsErrors", "notContainsErrors":
		template = 9 + slices.Index(blankRules, kind)
	case "timePeriod":
		for _, t := range cfTimePeriods {
			if t.name == attr(rule, "timePeriod") {
				template = t.template
				le.PutUint16(params, uint16(t.parameter))
			}
		}
	case "aboveAverage":
		above, equal := attrBool(rule, "aboveAverage", true), attrBool(rule, "equalAverage", false)
		switch {
		case above && !equal:
			template = 0x19
		case !above && !equal:
			template = 0x1A
		case above:
			template = 0x1D
		default:
			template = 0x1E
		}
		le.PutUint16(params, uint16(attrInt(rule, "stdDev", 0)))
	default:
		e.lose("xls.conditional-format", s.name, "", "a conditional format of an unknown type is not written")
		return nil, false
	}
	if !child(rule, "extLst").IsZero() {
		e.lose("xls.extension", s.name, "", "the extension of a conditional format is not written")
	}
	failed := false
	formula := func(text string) []byte {
		rgce, extra, err := e.ruleTokens(text, at)
		// The lengths of these records count no data after the tokens.
		if err != nil || len(extra) > 0 || len(rgce) > 0xFFFF {
			message := "array constants are not written here"
			if err != nil {
				message = err.Error()
			}
			e.lose("xls.formula", s.name, "", "a conditional format is not written: "+message)
			failed = true
			return nil
		}
		return rgce
	}
	var formulas [2][]byte
	for i, f := range children(rule, "formula") {
		if i < 2 && ct <= 2 {
			formulas[i] = formula(f.Text())
		}
	}
	var dxf []byte
	if v := attr(rule, "dxfId"); v != "" {
		if d, ok := e.wb.Styles().Differential(attrInt(rule, "dxfId", -1)); ok {
			dxf = e.styles.differential(d)
		}
	}
	var b body
	b.u8(ct, operator)
	b.u16(len(formulas[0]), len(formulas[1]))
	if plain {
		if dxf == nil {
			dxf = e.styles.differential(spreadsheet.DifferentialStyle{})
		}
		b.bytes(dxf)
		b.bytes(formulas[0])
		b.bytes(formulas[1])
		return b, !failed
	}
	b.u32(len(dxf))
	if len(dxf) == 0 {
		b.u16(0)
	}
	b.bytes(dxf)
	b.bytes(formulas[0])
	b.bytes(formulas[1])
	b.u16(0) // no formula of the active cell
	b.u8(boolInt(attrBool(rule, "stopIfTrue", false)) << 1)
	b.u16(attrInt(rule, "priority", 1), template)
	b.u8(len(params))
	b.bytes(params)

	// A threshold of a colour scale, data bar or icon set (2.5.33).
	cfvo := func(n markup.Node) {
		typ := max(1, slices.Index(cfvoKinds, attr(n, "type")))
		var rgce []byte
		number := 0.0
		if v := attr(n, "val"); v != "" && typ != 2 && typ != 3 {
			if x, err := strconv.ParseFloat(v, 64); err == nil {
				number = x
			} else {
				rgce = formula(v)
			}
		}
		b.u8(typ)
		b.u16(len(rgce))
		b.bytes(rgce)
		if len(rgce) == 0 && typ != 2 && typ != 3 {
			b.f64(number)
		}
	}
	color := func(n markup.Node) {
		c := colorOf(n)
		switch {
		case c.Kind == spreadsheet.ThemeColor:
			b.u32(3, int(c.Value))
		case c.Kind == spreadsheet.NoColor:
			b.u32(0, 0)
			c.Tint = 0
		default:
			argb, ok := e.wb.Styles().ResolveColor(spreadsheet.Color{Kind: c.Kind, Value: c.Value})
			if !ok {
				argb = 0xFF000000
			}
			b.u32(2)
			b.u8(int(argb>>16), int(argb>>8), int(argb), int(argb>>24))
		}
		b.f64(c.Tint)
	}
	// The position of a point of a scale of n points.
	position := func(i, n int) float64 { return float64(i) / float64(max(n-1, 1)) }
	switch ct {
	case 3:
		scale := child(rule, "colorScale")
		points, colors := children(scale, "cfvo"), children(scale, "color")
		n := min(len(points), len(colors), 3)
		if n < 2 {
			return nil, false
		}
		b.u16(0)
		b.u8(0, n, n, 3)
		for i := range n {
			cfvo(points[i])
			b.f64(position(i, n))
		}
		for i := range n {
			b.f64(position(i, n))
			color(colors[i])
		}
	case 4:
		bar := child(rule, "dataBar")
		points := children(bar, "cfvo")
		if len(points) < 2 {
			return nil, false
		}
		options := 0
		if attrBool(bar, "showValue", true) {
			options |= 2
		}
		b.u16(0)
		b.u8(0, options, attrInt(bar, "minLength", 10), attrInt(bar, "maxLength", 90))
		color(child(bar, "color"))
		cfvo(points[0])
		cfvo(points[1])
	case 5:
		b.u16(4)
		b.u8(0, int(params[0]))
		b.u16(attrInt(rule, "rank", 10))
	case 6:
		set := child(rule, "iconSet")
		points := children(set, "cfvo")
		options := 0
		if !attrBool(set, "showValue", true) {
			options |= 1
		}
		if attrBool(set, "reverse", false) {
			options |= 4
		}
		icons := slices.Index(iconSets, cmpOr(attr(set, "iconSet"), "3TrafficLights1"))
		if icons < 0 || len(points) < 3 || len(points) > 5 {
			e.lose("xls.conditional-format", s.name, "", "an icon set the format does not have is not written")
			return nil, false
		}
		b.u16(0)
		b.u8(0, len(points), icons, options)
		for _, p := range points {
			cfvo(p)
			b.u8(boolInt(attrBool(p, "gte", true)))
			b.u32(0)
		}
	}
	return b, !failed
}

var (
	validationKinds     = []string{"none", "whole", "decimal", "list", "date", "time", "textLength", "custom"}
	validationOperators = []string{"between", "notBetween", "equal", "notEqual", "greaterThan", "lessThan",
		"greaterThanOrEqual", "lessThanOrEqual"}
)

// validations writes the DVal and Dv records ([MS-XLS] 2.4.95, 2.4.96).
func (e *exporter) validations(r *records, s *outSheet) {
	var out []body
	for _, v := range children(child(s.root, "dataValidations"), "dataValidation") {
		list := e.ranges(s.name, attr(v, "sqref"))
		if len(list) == 0 {
			continue
		}
		flags := max(0, slices.Index(validationKinds, attr(v, "type"))) |
			max(0, slices.Index([]string{"stop", "warning", "information"}, attr(v, "errorStyle")))<<4 |
			max(0, slices.Index(validationOperators, attr(v, "operator")))<<20
		for _, f := range []struct {
			name string
			mask int
		}{{"allowBlank", 0x100}, {"showDropDown", 0x200}, {"showInputMessage", 0x40000}, {"showErrorMessage", 0x80000}} {
			if attrBool(v, f.name, false) {
				flags |= f.mask
			}
		}
		var formulas body
		failed := false
		for _, name := range []string{"formula1", "formula2"} {
			text := child(v, name).Text()
			var rgce []byte
			switch {
			case text == "":
			case name == "formula1" && attr(v, "type") == "list" && len(text) >= 2 && text[0] == '"' && text[len(text)-1] == '"':
				// A list typed into the rule is one string with NULs between
				// its items.
				flags |= 0x80
				items := strings.ReplaceAll(unescape(text[1:len(text)-1]), `""`, `"`)
				u := units(strings.ReplaceAll(items, ",", "\x00"), 255)
				b := body{0x17, byte(len(u))}
				b.flagged(u)
				rgce = b
			default:
				var extra []byte
				var err error
				rgce, extra, err = e.ruleTokens(text, list[0])
				if err != nil || len(extra) > 0 {
					e.lose("xls.formula", s.name, "", "a validation is not written")
					failed = true
				}
			}
			formulas.u16(len(rgce), 0)
			formulas.bytes(rgce)
		}
		if failed {
			continue
		}
		var b body
		b.u32(flags)
		for _, name := range []string{"promptTitle", "errorTitle", "prompt", "error"} {
			text := unescape(attr(v, name))
			if text == "" {
				text = "\x00"
			}
			b.long(string(utf16.Decode(units(text, 255))))
		}
		b.bytes(formulas)
		b.sqref(list)
		out = append(out, b)
	}
	if len(out) == 0 {
		return
	}
	var head body
	head.u16(0)
	head.u32(0, 0, -1, len(out))
	r.put(recDVal, head)
	for _, b := range out {
		r.put(recDv, b)
	}
}

// lossOnce records a loss of the whole workbook once.

// hyperlinkObject is the class of a standard link and the hyperlink object
// that follows it ([MS-OSHARED] 2.3.7.1).
func hyperlinkObject(display, target, location string) []byte {
	var b body
	b.bytes([]byte{0xD0, 0xC9, 0xEA, 0x79, 0xF9, 0xBA, 0xCE, 0x11, 0x8C, 0x82, 0x00, 0xAA, 0x00, 0x4B, 0xA9, 0x0B})
	flags := 0
	if display != "" {
		flags |= 0x14
	}
	if target != "" {
		flags |= 1
		if strings.Contains(target, ":") {
			flags |= 2
		}
	}
	if location != "" {
		flags |= 8
	}
	b.u32(2, flags)
	text := func(s string) []uint16 { return append(units(s, 2083), 0) }
	sized := func(s string) {
		u := text(s)
		b.u32(len(u))
		for _, c := range u {
			b.u16(int(c))
		}
	}
	if display != "" {
		sized(display)
	}
	if target != "" {
		b.bytes(urlMoniker[:])
		u := text(target)
		b.u32(2 * len(u))
		for _, c := range u {
			b.u16(int(c))
		}
	}
	if location != "" {
		sized(location)
	}
	return b
}
