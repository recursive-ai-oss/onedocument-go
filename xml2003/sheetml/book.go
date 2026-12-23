package sheetml

import (
	"bytes"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xml2003/internal/common"
)

type book struct {
	c       *common.Conversion
	styles  styles
	sheets  []*sheet
	renamed map[string]string // old sheet names, folded, to new ones
	dates   numfmt.DateSystem

	cells, made int
	comments    int
	rules       int
}

// The most of each that is carried over. Excel files hold far fewer, and each
// costs the workbook a search of those before it.
const (
	maxComments = 10_000
	maxLinks    = 65_530 // Excel's own bound for a sheet
	maxRules    = 10_000
	maxNames    = 10_000
)

// workbookViewState are the children of x:ExcelWorkbook that describe the
// window it was open in.
var workbookViewState = map[string]bool{"WindowHeight": true, "WindowWidth": true, "WindowTopX": true,
	"WindowTopY": true, "ActiveSheet": true, "FirstVisibleSheet": true, "TabRatio": true, "SelectedSheets": true,
	"HideHorizontalScrollBar": true, "HideVerticalScrollBar": true, "HideWorkbookTabs": true,
	"MinimizedWindow": true, "HideWindow": true, "DisplayInkNotes": true, "RefModeR1C1": true,
	"ProtectStructure": true, "ProtectWindows": true, "Date1904": true, "Calculation": true, "Iteration": true,
	"MaxIterations": true, "MaxChange": true, "PrecisionAsDisplayed": true}

func convert(c *common.Conversion, root markup.Node) (*spreadsheet.Workbook, error) {
	b := &book{c: c, renamed: map[string]string{}}
	b.styles = styles{c: c, raw: map[string]*rawStyle{}, index: map[styleKey]int{}}

	var names, excel markup.Node
	for e := range root.Elements() {
		switch {
		case e.Is(Namespace, "Worksheet"):
			b.sheets = append(b.sheets, &sheet{node: e, rows: map[int]*row{}})
		case e.Is(Namespace, "Styles"):
			b.styles.read(e)
		case e.Is(Namespace, "Names"):
			names = e
		case e.Is(nsExcel, "ExcelWorkbook"):
			excel = e
		case e.NamespaceURI() == common.NSOffice:
			if e.LocalName() == "SmartTagType" {
				c.Omit(e, "smartTags", "smart tags are left out")
			}
		case e.Is(nsExcel, "ComponentOptions"):
		case e.Is(nsExcel, "SupBook"):
			c.Omit(e, "externalLinks", "the cached values of other workbooks are left out")
		case e.LocalName() == "PivotCache":
			c.Omit(e, "pivotTables", "pivot tables are left out; their cells are kept")
		case e.LocalName() == "SmartTags":
			c.Omit(e, "smartTags", "smart tags are left out")
		default:
			c.Unmapped(e)
		}
	}
	if len(b.sheets) == 0 {
		return nil, diag.NewError(diag.ErrFormat, "xml2003.no-sheets", common.At(root), "the workbook has no worksheet")
	}
	if len(b.sheets) > c.Lim.MaxParts {
		return nil, &diag.LimitError{Limit: "MaxParts", Max: int64(c.Lim.MaxParts)}
	}

	lim := common.Reopen(c.Lim)
	base := spreadsheet.New(spreadsheet.WithLimits(lim))
	if !excel.Child(nsExcel, "Date1904").IsZero() {
		b.dates = numfmt.Date1904
		if err := base.SetDateSystem(numfmt.Date1904); err != nil {
			return nil, err
		}
	}
	b.styles.into = base.Styles()
	b.namedStyles()

	b.sheetNames()
	if err := base.SheetAt(0).SetName(b.sheets[0].name); err != nil {
		return nil, err
	}
	for _, s := range b.sheets[1:] {
		if _, err := base.AddSheet(s.name); err != nil {
			return nil, err
		}
	}

	// The cells are written as markup, which keeps stored results beside their
	// formulas; what stands around them is added through the workbook.
	bodies := make([][]byte, len(b.sheets))
	for i, s := range b.sheets {
		body, err := b.worksheet(s)
		if err != nil {
			return nil, err
		}
		bodies[i] = body
	}

	var first bytes.Buffer
	if _, err := base.WriteTo(&first); err != nil {
		return nil, err
	}
	pkg, err := opc.OpenBytes(first.Bytes(), opc.WithLimits(lim))
	if err != nil {
		return nil, err
	}
	for i, s := range b.sheets {
		part := pkg.Part("/xl/worksheets/sheet" + strconv.Itoa(i+1) + ".xml")
		if part == nil {
			return nil, diag.NewError(diag.ErrInvalid, "xml2003.sheet-part", diag.Location{}, "a sheet has no part")
		}
		part.SetData(bodies[i])
		if err := b.relate(part, s); err != nil {
			return nil, err
		}
	}
	if err := c.Properties(root, pkg); err != nil {
		return nil, err
	}
	var second bytes.Buffer
	if _, err := pkg.WriteTo(&second); err != nil {
		return nil, err
	}
	w, err := spreadsheet.OpenBytes(second.Bytes(), spreadsheet.WithLimits(lim))
	if err != nil {
		return nil, err
	}

	for i, s := range b.sheets {
		if err := b.finish(w.SheetAt(i), s); err != nil {
			return nil, err
		}
	}
	b.names(w, names)
	b.workbookOptions(w, excel)
	return b.commentFormatting(w, lim)
}

// commentFormatting gives the comments that have formatted text that text. The
// workbook takes plain text, so its comments part is rewritten and the workbook
// read again.
func (b *book) commentFormatting(w *spreadsheet.Workbook, lim diag.Limits) (*spreadsheet.Workbook, error) {
	formatted := func(c comment) bool { return c.rich != "" }
	if !slices.ContainsFunc(b.sheets, func(s *sheet) bool { return slices.ContainsFunc(s.comments, formatted) }) {
		return w, nil
	}
	var saved bytes.Buffer
	if _, err := w.WriteTo(&saved); err != nil {
		return nil, err
	}
	pkg, err := opc.OpenBytes(saved.Bytes(), opc.WithLimits(lim))
	if err != nil {
		return nil, err
	}
	for i, s := range b.sheets {
		rich := map[string]string{}
		for _, c := range s.comments {
			if formatted(c) {
				rich[spreadsheet.ColumnName(c.col)+strconv.Itoa(c.row)] = c.rich
			}
		}
		part := pkg.Part("/xl/worksheets/sheet" + strconv.Itoa(i+1) + ".xml")
		if len(rich) == 0 || part == nil {
			continue
		}
		rels, err := part.Relationships()
		if err != nil {
			return nil, err
		}
		rel, ok := rels.First(nsRel + "/comments")
		if !ok {
			continue
		}
		if err := formatComments(rels.Part(rel), rich, lim); err != nil {
			return nil, err
		}
	}
	var out bytes.Buffer
	if _, err := pkg.WriteTo(&out); err != nil {
		return nil, err
	}
	return spreadsheet.OpenBytes(out.Bytes(), spreadsheet.WithLimits(lim))
}

func formatComments(part *opc.Part, rich map[string]string, lim diag.Limits) error {
	data, err := part.Data()
	if err != nil {
		return err
	}
	tree, err := markup.Parse(data, markup.WithLimits(lim))
	if err != nil {
		return err
	}
	for c := range tree.Root().Child(nsMain, "commentList").Elements() {
		ref, _ := c.Attr("", "ref")
		if text := c.Child(nsMain, "text"); rich[ref] != "" && !text.IsZero() {
			if _, err := text.ReplaceXML("<text>" + rich[ref] + "</text>"); err != nil {
				return err
			}
		}
	}
	part.SetData(tree.Bytes())
	return nil
}

// namedStyles adds the styles that have a name of their own.
func (b *book) namedStyles() {
	for _, id := range slices.Sorted(maps.Keys(b.styles.raw)) {
		r := b.styles.raw[id]
		if r.name == "" || r.name == "Normal" || id == "Default" {
			continue
		}
		if err := b.styles.into.AddNamedStyle(r.name, b.styles.style(b.styles.resolved(id))); err != nil {
			b.c.Omit(r.node, "cellStyleNames", "a named cell style cannot be stored")
		}
	}
}

// styleName records that a cell's link to a named style is not kept.
func (b *book) styleName(at markup.Node, id string) {
	if r := b.styles.raw[id]; r != nil && r.name != "" && r.name != "Normal" && id != "Default" {
		b.c.Omit(at, "cellStyleNames", "cells keep the format of a named style and not its name")
	}
}

const (
	nsMain = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	nsRel  = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
)

// worksheet reads a sheet's cells and writes its part.
func (b *book) worksheet(s *sheet) ([]byte, error) {
	var table, filter markup.Node
	for e := range s.node.Elements() {
		switch {
		case e.Is(Namespace, "Table"):
			table = e
		case e.Is(nsExcel, "AutoFilter"):
			filter = e
		case e.Is(Namespace, "Names"), e.Is(nsExcel, "WorksheetOptions"), e.Is(nsExcel, "ConditionalFormatting"),
			e.Is(nsExcel, "DataValidation"), e.Is(nsExcel, "PageBreaks"), e.LocalName() == "Sorting",
			e.LocalName() == "Phonetic":
		case e.LocalName() == "PivotTable":
			b.c.Omit(e, "pivotTables", "pivot tables are left out; their cells are kept")
		case e.LocalName() == "SmartTags":
			b.c.Omit(e, "smartTags", "smart tags are left out")
		case e.LocalName() == "QueryTable":
			b.c.Omit(e, "externalLinks", "queries of other data are left out; their cells are kept")
		default:
			b.c.Unmapped(e)
		}
	}
	if err := b.table(s, table); err != nil {
		return nil, err
	}
	if err := b.fillArrays(s); err != nil {
		return nil, err
	}

	var x strings.Builder
	x.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" + `<worksheet xmlns="` + nsMain +
		`" xmlns:r="` + nsRel + `">`)
	x.WriteString(s.format)
	if len(s.columns) > 0 {
		x.WriteString("<cols>")
		for _, c := range s.columns {
			x.WriteString(`<col min="` + strconv.Itoa(c.min) + `" max="` + strconv.Itoa(c.max) + `"` + c.attrs)
			if c.style != 0 {
				x.WriteString(` style="` + strconv.Itoa(c.style) + `"`)
			}
			x.WriteString("/>")
		}
		x.WriteString("</cols>")
	}
	x.WriteString("<sheetData>")
	for _, n := range slices.Sorted(maps.Keys(s.rows)) {
		writeRow(&x, n, s.rows[n])
	}
	x.WriteString("</sheetData>")
	b.autoFilter(&x, filter)
	if len(s.merges) > 0 {
		x.WriteString(`<mergeCells count="` + strconv.Itoa(len(s.merges)) + `">`)
		for _, m := range s.merges {
			x.WriteString(`<mergeCell ref="` + m.ref() + `"/>`)
		}
		x.WriteString("</mergeCells>")
	}
	if len(s.links) > 0 {
		x.WriteString("<hyperlinks>")
		ids := map[string]int{}
		for _, l := range s.links {
			x.WriteString(`<hyperlink ref="` + l.at.ref() + `"`)
			if l.url != "" {
				id, ok := ids[l.url]
				if !ok {
					id = len(ids) + 1
					ids[l.url] = id
				}
				x.WriteString(` r:id="rIdLink` + strconv.Itoa(id) + `"`)
			}
			if l.location != "" {
				common.Attr(&x, "location", l.location)
			}
			if l.tooltip != "" {
				common.Attr(&x, "tooltip", l.tooltip)
			}
			x.WriteString("/>")
		}
		x.WriteString("</hyperlinks>")
	}
	x.WriteString("</worksheet>")
	return []byte(x.String()), nil
}

// relate adds the relationships a sheet part's links name, with the ids
// worksheet gave them.
func (b *book) relate(part *opc.Part, s *sheet) error {
	n := 0
	seen := map[string]bool{}
	for _, l := range s.links {
		if l.url == "" || seen[l.url] {
			continue
		}
		seen[l.url] = true
		n++
		rels, err := part.Relationships()
		if err != nil {
			return err
		}
		rels.Set(opc.Relationship{ID: "rIdLink" + strconv.Itoa(n), Type: nsRel + "/hyperlink", Target: l.url,
			External: true})
	}
	return nil
}

func writeRow(x *strings.Builder, n int, r *row) {
	number := strconv.Itoa(n)
	x.WriteString(`<row r="` + number + `"` + r.attrs)
	if r.style != 0 {
		x.WriteString(` s="` + strconv.Itoa(r.style) + `" customFormat="1"`)
	}
	x.WriteString(">")
	// Cells that the file holds come before the blanks made at their places.
	slices.SortStableFunc(r.cells, func(a, b cell) int {
		if a.col != b.col {
			return a.col - b.col
		}
		switch {
		case a.node.IsZero() == b.node.IsZero():
			return 0
		case a.node.IsZero():
			return 1
		}
		return -1
	})
	last := 0
	for _, c := range r.cells {
		if c.col == last {
			continue
		}
		last = c.col
		x.WriteString(`<c r="` + spreadsheet.ColumnName(c.col) + number + `"`)
		if c.style != 0 {
			x.WriteString(` s="` + strconv.Itoa(c.style) + `"`)
		}
		if c.kind != "" {
			x.WriteString(` t="` + c.kind + `"`)
		}
		x.WriteString(">")
		if c.formula != "" {
			x.WriteString("<f")
			if c.array != "" {
				x.WriteString(` t="array" ref="` + c.array + `"`)
			}
			x.WriteString(">" + common.Escape(c.formula) + "</f>")
		}
		if c.value != "" || c.kind == "str" {
			x.WriteString("<v>" + c.value + "</v>")
		}
		if c.inline != "" {
			x.WriteString("<is>" + c.inline + "</is>")
		}
		x.WriteString("</c>")
	}
	x.WriteString("</row>")
}

// fillArrays gives every cell of an array formula's range a record, which
// Excel requires, and drops the formulas that other cells of the range have.
func (b *book) fillArrays(s *sheet) error {
	s.arrays = slices.Clip(s.arrays)
	for _, a := range s.arrays {
		merged := slices.ContainsFunc(s.merges, a.overlaps)
		for r := a.r1; r <= a.r2; r++ {
			line := s.row(r)
			have := map[int]bool{}
			for i := range line.cells {
				c := &line.cells[i]
				if c.col < a.c1 || c.col > a.c2 {
					continue
				}
				have[c.col] = true
				anchor := r == a.r1 && c.col == a.c1
				switch {
				case anchor && merged:
					b.c.Repaired(c.node, "bad-array", "an array formula over merged cells is kept as a plain formula")
					c.array = ""
				case !anchor && !merged && c.formula != "":
					b.c.Repaired(c.node, "bad-array", "a formula inside an array formula's range is left out")
					c.formula, c.array = "", ""
					if c.kind == "str" {
						c.kind, c.inline, c.value = "inlineStr", "<t>"+c.value+"</t>", ""
					}
				}
			}
			if merged {
				continue
			}
			for col := a.c1; col <= a.c2; col++ {
				if have[col] {
					continue
				}
				if err := b.count(); err != nil {
					return err
				}
				line.cells = append(line.cells, cell{col: col})
			}
		}
	}
	return nil
}

func (b *book) link(s *sheet, n markup.Node, r, col int, href string) {
	if !common.SafeLink(href) {
		b.c.Omit(n, "links", "links of a kind that can run code are left out")
		return
	}
	if len(s.links) >= maxLinks {
		b.c.Omit(n, "links", "links past 65,530 on a sheet are left out")
		return
	}
	l := link{at: area{r, col, r, col}}
	l.url, l.location, _ = strings.Cut(href, "#")
	l.url = uriReference(l.url)
	if v, ok := n.Attr(nsExcel, "HRefScreenTip"); ok {
		l.tooltip = clip(v, 255)
	}
	if l.url == "" && l.location == "" {
		return
	}
	s.links = append(s.links, l)
}

// uriReference escapes what a relationship target cannot hold.
func uriReference(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c <= 0x20 || c == '"' || c == '<' || c == '>' || c == '\\' || c == '^' || c == '`' ||
			c == '{' || c == '|' || c == '}' || c >= 0x7f {
			const hex = "0123456789ABCDEF"
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func (b *book) comment(s *sheet, n markup.Node, r, col int) {
	if b.comments >= maxComments {
		b.c.Omit(n, "comments", "comments past 10,000 are left out")
		return
	}
	data := n.Child(Namespace, "Data")
	if data.IsZero() {
		return
	}
	b.comments++
	m := comment{row: r, col: col, author: attr(n, "Author"), text: data.Text()}
	if !data.FirstElement().IsZero() {
		m.rich = b.richText(data, 0)
	}
	s.comments = append(s.comments, m)
}

// finish adds to a sheet of the finished workbook what stands around its
// cells.
func (b *book) finish(out *spreadsheet.Sheet, s *sheet) error {
	if err := out.Load(); err != nil {
		return err
	}
	for _, m := range s.comments {
		if err := out.SetComment(spreadsheet.Ref{Row: m.row, Column: m.col}, m.author, m.text); err != nil {
			b.c.Repaired(s.node, "bad-comment", "a comment cannot be stored and is left out")
		}
	}
	var options, breaks markup.Node
	for e := range s.node.Elements() {
		switch {
		case e.Is(nsExcel, "WorksheetOptions"):
			options = e
		case e.Is(nsExcel, "PageBreaks"):
			breaks = e
		case e.Is(nsExcel, "DataValidation"):
			b.validation(out, e)
		case e.Is(nsExcel, "ConditionalFormatting"):
			b.conditional(out, e)
		}
	}
	b.options(out, s, options, breaks)
	return out.Err()
}

var builtInNames = map[string]bool{"Print_Area": true, "Print_Titles": true, "_FilterDatabase": true,
	"Criteria": true, "Extract": true}

// names defines the names of the workbook and of each sheet.
func (b *book) names(w *spreadsheet.Workbook, workbook markup.Node) {
	count := 0
	define := func(n markup.Node, sheet string) {
		if !n.Is(Namespace, "NamedRange") {
			b.c.Unmapped(n)
			return
		}
		if count >= maxNames {
			b.c.Omit(n, "unmapped", "names past 10,000 are left out")
			return
		}
		name, refers := attr(n, "Name"), attr(n, "RefersTo")
		body, ok := strings.CutPrefix(refers, "=")
		if !ok {
			b.c.Repaired(n, "bad-name", "a name that refers to nothing is left out")
			return
		}
		var parts []string
		for _, p := range splitList(body) {
			f, ok := b.formula(n, "="+p, calc.Cell{Row: 1, Column: 1})
			if !ok {
				return
			}
			parts = append(parts, f)
		}
		d := spreadsheet.DefinedName{Name: name, Sheet: sheet, Formula: strings.Join(parts, ","),
			Hidden: attr(n, "Hidden") == "1"}
		if builtInNames[name] {
			d.Name = "_xlnm." + name
			// A built-in name belongs to the sheet it refers to.
			if d.Sheet == "" {
				if f, err := calc.Parse(parts[0]); err == nil {
					if r, ok := f.Root.(*calc.RefNode); ok && w.Sheet(r.Sheet.First) != nil {
						d.Sheet = w.Sheet(r.Sheet.First).Name()
					}
				}
			}
		}
		if err := w.DefineName(d); err != nil {
			b.c.Repaired(n, "bad-name", "a name Excel does not accept is left out: "+common.Shorten(name))
			return
		}
		count++
	}
	for n := range workbook.Elements() {
		define(n, "")
	}
	for _, s := range b.sheets {
		for n := range s.node.Child(Namespace, "Names").Elements() {
			define(n, s.name)
		}
	}
}

func (b *book) workbookOptions(w *spreadsheet.Workbook, excel markup.Node) {
	var calculation spreadsheet.Calculation
	changed := false
	var protection spreadsheet.WorkbookProtection
	for e := range excel.Elements() {
		text := strings.TrimSpace(e.Text())
		switch name := e.LocalName(); name {
		case "ProtectStructure":
			protection.LockStructure = !strings.EqualFold(text, "False")
		case "ProtectWindows":
			protection.LockWindows = !strings.EqualFold(text, "False")
		case "Calculation":
			calculation.Manual = text == "ManualCalculation"
			changed = changed || calculation.Manual
		case "Iteration":
			calculation.Iterative, changed = true, true
		case "MaxIterations":
			if v, _, ok := common.Int(text); ok && v > 0 && v <= 32767 {
				calculation.IterateCount = int(v)
			}
		case "MaxChange":
			if v, ok := common.Float(text); ok && v > 0 {
				calculation.MaxChange = v
			}
		case "PrecisionAsDisplayed":
			calculation.PrecisionAsDisplayed, changed = true, true
		case "SupBook":
			b.c.Omit(e, "externalLinks", "the cached values of other workbooks are left out")
		default:
			if !workbookViewState[name] {
				b.c.Omit(e, "settings", "settings with no counterpart are left out, such as "+common.Shorten(e.QName()))
			}
		}
	}
	if changed {
		if err := w.SetCalculation(calculation); err != nil {
			b.c.Repaired(excel, "bad-value", "the calculation settings cannot be stored")
		}
	}
	if protection.LockStructure || protection.LockWindows {
		if err := w.Protect("", protection); err != nil {
			b.c.Repaired(excel, "bad-value", "the protection of the workbook cannot be stored")
		}
	}
}

// xstring writes text for SpreadsheetML, where _xHHHH_ stands for a character
// (ECMA-376 Part 1, 22.9.2.19), so text that looks like one has its first
// underscore written that way.
func xstring(s string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, "_x")
		if i < 0 {
			break
		}
		b.WriteString(common.Escape(s[:i]))
		if len(s) >= i+7 && s[i+6] == '_' && isHex(s[i+2:i+6]) {
			b.WriteString("_x005F_")
		} else {
			b.WriteString("_")
		}
		s = s[i+1:]
	}
	b.WriteString(common.Escape(s))
	return b.String()
}

func isHex(s string) bool {
	_, err := strconv.ParseUint(s, 16, 32)
	return err == nil
}

// maxCellText is the longest text of a cell, in UTF-16 units.
const maxCellText = 32767

func textElement(s string) string { return `<t xml:space="preserve">` + xstring(s) + "</t>" }

func (b *book) cellText(at markup.Node, s string) string {
	if len(s) > maxCellText && len(utf16.Encode([]rune(s))) > maxCellText {
		b.c.Repaired(at, "text-too-long", "the text of a cell is cut at 32,767 characters")
		return clip(s, maxCellText)
	}
	return s
}
