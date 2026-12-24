package ods

import (
	"cmp"
	"encoding/base64"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/internal/pyscript"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/internal/odfchart"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func encodeName(s string) string { return odf.EncodeName(s) }

type writer struct {
	wb   *spreadsheet.Workbook
	c    config
	loss diag.LossReport
	said map[string]bool
	s    styleWriter

	nullDate    time.Time
	validations strings.Builder
	validation  int
	layouts     strings.Builder
	masters     strings.Builder
	pages       int
	files       []file
	filed       map[string]string

	charts       odfchart.Charts
	chartObjects []*odfchart.Object
	objects      int
	cells        int
}

type file struct {
	name, mediaType string
	data            []byte
}

func (w *writer) lose(code, message string) {
	if !w.said[code] {
		w.said[code] = true
		w.loss.Add("ods."+code, diag.Omitted, diag.Location{}, message)
	}
}

func export(wb *spreadsheet.Workbook, c config) (*odf.Package, *diag.LossReport, error) {
	media := odf.MediaSpreadsheet
	switch c.format {
	case format.Unknown, format.ODS:
	case format.OTS:
		media = odf.MediaSpreadsheetTemplate
	case format.FODS:
		if c.password != "" {
			return nil, nil, diag.NewError(diag.ErrInvalid, "ods.flat-password", diag.Location{},
				"a flat document cannot be encrypted")
		}
	default:
		return nil, nil, diag.NewError(diag.ErrInvalid, "ods.format", diag.Location{},
			"not an OpenDocument spreadsheet format: "+c.format.String())
	}
	w := &writer{wb: wb, c: c, said: map[string]bool{}, filed: map[string]string{},
		nullDate: time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)}
	if wb.DateSystem() == numfmt.Date1904 {
		w.nullDate = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	w.s = styleWriter{styles: wb.Styles(), loss: w.lose, data: map[string]string{}, faces: map[string]bool{},
		named: map[string]string{}, texts: map[spreadsheet.Font]string{}, sizes: map[string]string{}}
	w.s.defaults()
	// The page a sheet without settings prints on: no header and no footer.
	w.layouts.WriteString(`<style:page-layout style:name="pm0"><style:page-layout-properties/></style:page-layout>`)
	w.masters.WriteString(`<style:master-page style:name="Default" style:page-layout-name="pm0"><style:header style:display="false"/>` +
		`<style:footer style:display="false"/></style:master-page>`)

	if err := bridge.TextFits(wb); err != nil {
		return nil, nil, err
	}
	names := wb.Names()
	var tables, ranges, settings strings.Builder
	database := 0
	for s := range wb.Sheets() {
		if s.Kind() != spreadsheet.Worksheet {
			w.lose("sheet-kinds", "chart, dialog and macro sheets are left out")
			continue
		}
		if err := s.Load(); err != nil {
			return nil, nil, err
		}
		if err := w.table(&tables, s, names); err != nil {
			return nil, nil, err
		}
		w.databaseRanges(&ranges, &database, s)
		w.settings(&settings, s)
	}
	if tables.Len() == 0 {
		tables.WriteString(`<table:table table:name="Sheet1"><table:table-column/><table:table-row><table:table-cell/></table:table-row></table:table>`)
	}

	var body strings.Builder
	if w.wb.DateSystem() == numfmt.Date1904 {
		body.WriteString(`<table:calculation-settings><table:null-date table:date-value="1904-01-01"/></table:calculation-settings>`)
	}
	if w.validations.Len() > 0 {
		body.WriteString("<table:content-validations>" + w.validations.String() + "</table:content-validations>")
	}
	body.WriteString(tables.String())
	body.WriteString(w.names(names, ""))
	if ranges.Len() > 0 {
		body.WriteString("<table:database-ranges>" + ranges.String() + "</table:database-ranges>")
	}
	protected := ""
	if wb.Protected() {
		if p, ok := wb.Protection(); ok {
			key, ok := bridge.GetPasswordKey(wb)
			if p.HasPassword && !ok {
				w.lose("passwords", "protection is written without its password")
			}
			if p.LockStructure {
				protected = ` table:structure-protected="true"`
				if ok {
					protected += protectionKey(key)
				}
			}
		}
	}

	var faces strings.Builder
	faces.WriteString("<office:font-face-decls>")
	fonts := make([]string, 0, len(w.s.faces))
	for f := range w.s.faces {
		fonts = append(fonts, f)
	}
	slices.Sort(fonts)
	for _, f := range fonts {
		faces.WriteString(element("style:font-face", "", "style:name", f, "svg:font-family", "'"+strings.ReplaceAll(f, "'", "")+"'"))
	}
	faces.WriteString("</office:font-face-decls>")
	declarations := odf.Declarations() + ` xmlns:calcext="` + nsCalcext + `" xmlns:config="` + nsConfig + `"`
	if !strings.Contains(odf.Declarations(), "xmlns:of=") {
		declarations += ` xmlns:of="urn:oasis:names:tc:opendocument:xmlns:of:1.2"`
	}
	if !strings.Contains(odf.Declarations(), "xmlns:loext=") {
		declarations += ` xmlns:loext="urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0"`
	}
	if !strings.Contains(odf.Declarations(), "xmlns:msoxl=") {
		declarations += ` xmlns:msoxl="http://schemas.microsoft.com/office/excel/formula"`
	}
	part := func(root, inner string) []byte {
		return []byte(`<?xml version="1.0" encoding="UTF-8"?>` + "\n<office:" + root + declarations +
			` office:version="1.3">` + inner + "</office:" + root + ">")
	}

	p, err := odf.New(media, odf.WithLimits(c.lim))
	if err != nil {
		return nil, nil, err
	}
	content := faces.String() + "<office:automatic-styles>" + w.s.auto.String() + "</office:automatic-styles><office:body><office:spreadsheet" +
		protected + ">" + body.String() + "</office:spreadsheet></office:body>"
	if err := p.Set(odf.ContentPart, "text/xml", part("document-content", content)); err != nil {
		return nil, nil, err
	}
	styles := faces.String() + "<office:styles>" + w.s.common.String() + "</office:styles><office:automatic-styles>" +
		w.layouts.String() + "</office:automatic-styles><office:master-styles>" + w.masters.String() + "</office:master-styles>"
	if err := p.Set(odf.StylesPart, "text/xml", part("document-styles", styles)); err != nil {
		return nil, nil, err
	}
	if settings.Len() > 0 {
		x := `<office:settings><config:config-item-set config:name="ooo:view-settings"><config:config-item-map-indexed config:name="Views">` +
			`<config:config-item-map-entry>` + item("ViewId", "string", "view1") +
			`<config:config-item-map-named config:name="Tables">` + settings.String() +
			`</config:config-item-map-named></config:config-item-map-entry></config:config-item-map-indexed></config:config-item-set></office:settings>`
		if err := p.Set(odf.SettingsPart, "text/xml", part("document-settings", x)); err != nil {
			return nil, nil, err
		}
	}
	if err := w.storeCharts(p); err != nil {
		return nil, nil, err
	}
	for _, f := range w.files {
		if err := p.Set(f.name, f.mediaType, f.data); err != nil {
			return nil, nil, err
		}
	}
	if err := w.metadata(p); err != nil {
		return nil, nil, err
	}
	if c.password != "" {
		if err := p.SetPassword(c.password, c.encryption...); err != nil {
			return nil, nil, err
		}
	}
	return p, &w.loss, nil
}

func item(name, kind, value string) string {
	return element("config:config-item", escape(value), "config:name", name, "config:type", kind)
}

func (w *writer) settings(out *strings.Builder, s *spreadsheet.Sheet) {
	v := s.View()
	if v.FrozenRows == 0 && v.FrozenColumns == 0 && !v.HideGridLines && v.ZoomPercent == 0 {
		return
	}
	var x strings.Builder
	if v.FrozenColumns > 0 {
		x.WriteString(item("HorizontalSplitMode", "short", "2") + item("HorizontalSplitPosition", "int", itoa(v.FrozenColumns)) +
			item("PositionRight", "int", itoa(v.FrozenColumns)))
	}
	if v.FrozenRows > 0 {
		x.WriteString(item("VerticalSplitMode", "short", "2") + item("VerticalSplitPosition", "int", itoa(v.FrozenRows)) +
			item("PositionBottom", "int", itoa(v.FrozenRows)))
	}
	if v.HideGridLines {
		x.WriteString(item("ShowGrid", "boolean", "false"))
	}
	if v.ZoomPercent != 0 {
		x.WriteString(item("ZoomValue", "int", itoa(v.ZoomPercent)))
	}
	out.WriteString(element("config:config-item-map-entry", x.String(), "config:name", s.Name()))
}

func (w *writer) databaseRanges(out *strings.Builder, n *int, s *spreadsheet.Sheet) {
	filter, filtered := s.AutoFilter()
	entry := func(name string, g spreadsheet.Range, buttons, header string) {
		out.WriteString(element("table:database-range", "", "table:name", name,
			"table:target-range-address", odfAddress(s.Name(), g, false), "table:display-filter-buttons", buttons,
			"table:contains-header", header))
	}
	if filtered {
		entry("__Anonymous_Sheet_DB__"+itoa(*n), filter, "true", "")
		*n++
	}
	for _, t := range s.Tables() {
		w.lose("tables", "a table is written as a database range, without its style and totals")
		header := ""
		if t.HeaderRows() == 0 {
			header = "false"
		}
		buttons := ""
		if t.HeaderRows() > 0 && !t.Node().Child(nsMain, "autoFilter").IsZero() {
			buttons = "true"
		}
		entry(t.Name(), t.Range(), buttons, header)
	}
}

// names writes the named ranges and expressions of one scope (Part 3, 9.4.11).
func (w *writer) names(all []spreadsheet.DefinedName, sheet string) string {
	var out strings.Builder
	for _, n := range all {
		if !strings.EqualFold(n.Sheet, sheet) || strings.HasPrefix(n.Name, "_xlnm.") {
			continue
		}
		f, err := calc.Parse(n.Formula)
		if err != nil {
			w.lose("names", "a name whose formula cannot be read is left out")
			continue
		}
		base := n.Sheet
		ref, isRef := f.Root.(*calc.RefNode)
		if isRef && ref.Sheet.First != "" {
			base = ref.Sheet.First
		}
		if base == "" {
			for s := range w.wb.Sheets() {
				base = s.Name()
				break
			}
		}
		baseAddress := "$" + quoteSheet(base) + ".$A$1"
		if isRef && ref.Sheet.First != "" && ref.Sheet.Last == "" && ref.Sheet.Book == "" && ref.Sheet.Path == "" &&
			ref.Trim == calc.TrimNone && (ref.Shape == calc.RefCell || ref.Shape == calc.RefArea) &&
			ref.From.AbsRow && ref.From.AbsColumn && (ref.Shape == calc.RefCell || ref.To.AbsRow && ref.To.AbsColumn) {
			g := spreadsheet.Range{From: spreadsheet.Ref{Row: ref.From.Row, Column: ref.From.Column}}
			g.To = g.From
			if ref.Shape == calc.RefArea {
				g.To = spreadsheet.Ref{Row: ref.To.Row, Column: ref.To.Column}
			}
			out.WriteString(element("table:named-range", "", "table:name", n.Name, "table:base-cell-address", baseAddress,
				"table:cell-range-address", odfAddress(ref.Sheet.First, g, true)))
			continue
		}
		if !f.Portable() {
			w.lose("formulas", "a formula says what OpenDocument formulas cannot")
		}
		out.WriteString(element("table:named-expression", "", "table:name", n.Name, "table:base-cell-address", baseAddress,
			"table:expression", "of:="+f.Format(calc.OpenFormula())))
	}
	if out.Len() == 0 {
		return ""
	}
	return "<table:named-expressions>" + out.String() + "</table:named-expressions>"
}

// formula writes a formula of the workbook as table:formula holds it.
func (w *writer) formula(text string) string {
	f, err := calc.Parse(text)
	if err != nil {
		w.lose("formulas", "a formula that cannot be read is written in Excel's syntax")
		return "msoxl:=" + text
	}
	if !f.Portable() {
		w.lose("formulas", "a formula says what OpenDocument formulas cannot")
	}
	return "of:=" + f.Format(calc.OpenFormula())
}

// paragraphs writes text as paragraphs, one a line. White space that would
// collapse is written as elements (Part 3, 6.1.2).
func paragraphs(runs []styledRun) string {
	var out, p strings.Builder
	space := true // a space here would be dropped
	spaces := 0
	style := ""
	var span strings.Builder
	flushSpaces := func(end bool) {
		if spaces == 0 {
			return
		}
		if !space && !end {
			span.WriteByte(' ')
			spaces--
		}
		if spaces > 0 {
			span.WriteString("<text:s")
			if spaces > 1 {
				span.WriteString(` text:c="` + itoa(spaces) + `"`)
			}
			span.WriteString("/>")
		}
		spaces, space = 0, true
	}
	flushSpan := func() {
		if span.Len() == 0 {
			return
		}
		if style != "" {
			p.WriteString(`<text:span text:style-name="` + style + `">` + span.String() + "</text:span>")
		} else {
			p.WriteString(span.String())
		}
		span.Reset()
	}
	end := func() {
		flushSpaces(true)
		flushSpan()
		if p.Len() == 0 {
			out.WriteString("<text:p/>")
		} else {
			out.WriteString("<text:p>" + p.String() + "</text:p>")
		}
		p.Reset()
		space = true
	}
	for _, r := range runs {
		if r.style != style {
			flushSpaces(false)
			flushSpan()
			style = r.style
		}
		start := 0
		text := func(to int) {
			if to > start {
				flushSpaces(false)
				span.WriteString(escape(r.text[start:to]))
				space = false
			}
		}
		for i := 0; i < len(r.text); i++ {
			switch c := r.text[i]; c {
			case ' ':
				text(i)
				spaces++
				start = i + 1
			case '\t', '\n', '\r':
				text(i)
				start = i + 1
				switch c {
				case '\t':
					flushSpaces(false)
					span.WriteString("<text:tab/>")
					space = false
				case '\n':
					end()
				}
			}
		}
		text(len(r.text))
	}
	end()
	return out.String()
}

type styledRun struct{ text, style string }

func plain(s string) []styledRun { return []styledRun{{text: s}} }

// safeLink reports a link target that does not run anything when followed.
func safeLink(url string) bool {
	scheme, _, found := strings.Cut(strings.TrimSpace(url), ":")
	if !found || strings.ContainsAny(scheme, "/?#") {
		return true
	}
	switch strings.ToLower(scheme) {
	case "http", "https", "mailto", "ftp", "ftps", "file", "tel":
		return true
	}
	return false
}

type extra struct {
	note     string
	link     string
	frames   strings.Builder
	spanRows int
	spanCols int
}

// cell writes what one cell holds: its attributes and its children.
func (w *writer) cell(c spreadsheet.Cell, x *extra) (attrs, inner string) {
	var a strings.Builder
	v := c.Value()
	f, hasFormula := c.Formula()
	if hasFormula {
		switch {
		case f.Kind == spreadsheet.DataTableFormula:
			w.lose("data-tables", "data tables are written as their results")
			hasFormula = false
		case f.Kind == spreadsheet.ArrayFormula && f.Range.From != c.Ref():
			hasFormula = false
		}
	}
	// The format has no place for the scripts PY numbers.
	if hasFormula && pyscript.Called(f.Text) {
		w.lose("formulas", "a formula that calls PY, whose script this format cannot hold, is written as its value")
		hasFormula = false
	}
	if hasFormula {
		a.WriteString(` table:formula="` + escape(w.formula(f.Text)) + `"`)
		if f.Kind == spreadsheet.ArrayFormula {
			a.WriteString(` table:number-matrix-columns-spanned="` + itoa(f.Range.To.Column-f.Range.From.Column+1) +
				`" table:number-matrix-rows-spanned="` + itoa(f.Range.To.Row-f.Range.From.Row+1) + `"`)
		}
	}
	var runs []styledRun
	switch v.Type {
	case spreadsheet.Number:
		var code string
		if id := c.StyleIndex(); id != 0 {
			code = w.s.styles.Style(id).NumberFormat
		}
		date, clock, percent := dateKind(code)
		number := strconv.FormatFloat(v.Number, 'g', -1, 64)
		whole, part := math.Modf(v.Number)
		switch {
		case date && v.Number >= 0 && v.Number < 2958466:
			t := w.nullDate.AddDate(0, 0, int(whole)).Add(time.Duration(math.Round(part*86400e3)) * time.Millisecond)
			value := t.Format("2006-01-02T15:04:05.999")
			value = strings.TrimSuffix(value, "T00:00:00")
			a.WriteString(` office:value-type="date" office:date-value="` + value + `"`)
		case clock && v.Number >= 0 && v.Number < 1e6:
			ms := int64(math.Round(v.Number * 86400e3))
			value := "PT" + itoa(int(ms/3600000)) + "H" + itoa(int(ms/60000%60)) + "M" +
				strconv.FormatFloat(float64(ms%60000)/1000, 'f', -1, 64) + "S"
			a.WriteString(` office:value-type="time" office:time-value="` + value + `"`)
		case percent:
			a.WriteString(` office:value-type="percentage" office:value="` + number + `"`)
		default:
			a.WriteString(` office:value-type="float" office:value="` + number + `"`)
		}
		runs = plain(c.DisplayText())
	case spreadsheet.String:
		a.WriteString(` office:value-type="string"`)
		rich := c.RichText()
		if len(rich) > 1 || len(rich) == 1 && rich[0].Font != nil {
			for _, r := range rich {
				style := ""
				if r.Font != nil {
					style = w.s.text(*r.Font)
				}
				runs = append(runs, styledRun{r.Text, style})
			}
		} else {
			runs = plain(v.Text)
		}
	case spreadsheet.Bool:
		word := strconv.FormatBool(v.Bool)
		a.WriteString(` office:value-type="boolean" office:boolean-value="` + word + `"`)
		runs = plain(strings.ToUpper(word))
	case spreadsheet.Error:
		// OpenDocument has no error value; this is how LibreOffice writes one.
		if !hasFormula {
			formula := "of:=" + v.Text
			if v.Text == "#SPILL!" || v.Text == "#CALC!" || v.Text == "#GETTING_DATA" {
				formula = "of:=#VALUE!"
			}
			a.WriteString(` table:formula="` + escape(formula) + `"`)
		}
		a.WriteString(` office:value-type="string" office:string-value="" calcext:value-type="error"`)
		runs = plain(v.Text)
	}
	var content strings.Builder
	content.WriteString(x.note)
	if runs != nil {
		text := paragraphs(runs)
		if x.link != "" {
			// The link covers the text of the first line.
			body, rest, _ := strings.Cut(strings.TrimPrefix(text, "<text:p>"), "</text:p>")
			if body != "<text:p/>" && !strings.HasPrefix(text, "<text:p/>") {
				text = `<text:p><text:a xlink:type="simple" xlink:href="` + escape(x.link) + `">` + body + "</text:a></text:p>" + rest
			}
		}
		content.WriteString(text)
	}
	content.WriteString(x.frames.String())
	return a.String(), content.String()
}

// span is a range of cells that have something in common.
type span struct {
	g    spreadsheet.Range
	name string // of a validation; "" for merged cells
}

type rowContent struct {
	cells []spreadsheet.Cell
}

func (w *writer) table(out *strings.Builder, s *spreadsheet.Sheet, names []spreadsheet.DefinedName) error {
	rows := map[int]*rowContent{}
	row := func(n int) *rowContent {
		r := rows[n]
		if r == nil {
			r = &rowContent{}
			rows[n] = r
		}
		return r
	}
	maxCol := 1
	for c := range s.Cells() {
		if err := w.c.stop.Step(); err != nil {
			return err
		}
		if w.cells++; w.cells > w.c.lim.MaxCells {
			return &diag.LimitError{Limit: "MaxCells", Max: int64(w.c.lim.MaxCells)}
		}
		r := row(c.Ref().Row)
		r.cells = append(r.cells, c)
		maxCol = max(maxCol, c.Ref().Column)
	}
	for r := range s.Rows() {
		row(r.Number())
	}
	extras := map[spreadsheet.Ref]*extra{}
	at := func(ref spreadsheet.Ref) *extra {
		x := extras[ref]
		if x == nil {
			x = &extra{}
			extras[ref] = x
			// A cell the sheet does not hold gets one to carry what is here.
			if !s.CellAt(ref.Row, ref.Column).Exists() {
				r := row(ref.Row)
				r.cells = append(r.cells, s.CellAt(ref.Row, ref.Column))
				maxCol = max(maxCol, ref.Column)
			}
		}
		return x
	}

	var spans []span
	for _, g := range s.MergedCells() {
		x := at(g.From)
		x.spanRows, x.spanCols = g.To.Row-g.From.Row+1, g.To.Column-g.From.Column+1
		spans = append(spans, span{g: g})
	}
	for _, v := range s.Validations() {
		name := w.addValidation(s.Name(), v)
		for _, g := range v.Ranges {
			spans = append(spans, span{g: g, name: name})
		}
	}
	for _, c := range s.Comments() {
		var lines strings.Builder
		if c.Author != "" {
			lines.WriteString("<dc:creator>" + escape(c.Author) + "</dc:creator>")
		}
		lines.WriteString(paragraphs(plain(c.Text)))
		at(c.Ref).note = "<office:annotation>" + lines.String() + "</office:annotation>"
	}
	if len(s.Threads()) > 0 {
		w.lose("threaded-comments", "replies and the state of threaded comments are left out")
	}
	for _, h := range s.Hyperlinks() {
		target := h.URL
		if target == "" && h.Location != "" {
			target = "#" + h.Location
			if f, err := calc.Parse(h.Location); err == nil {
				if ref, ok := f.Root.(*calc.RefNode); ok && ref.Sheet.First != "" && ref.Shape == calc.RefCell {
					target = "#" + quoteSheet(ref.Sheet.First) + "." + spreadsheet.ColumnName(ref.From.Column) + itoa(ref.From.Row)
				}
			}
		}
		if !safeLink(target) {
			w.lose("links", "a link that would run something is left out")
			continue
		}
		if h.Range.From.Valid() && target != "" {
			x := at(h.Range.From)
			x.link = target
			if v := s.CellAt(h.Range.From.Row, h.Range.From.Column).Value(); v.Type == spreadsheet.Empty {
				w.lose("links", "a link on an empty cell is left out")
			}
		}
	}
	if err := w.drawings(s, at); err != nil {
		return err
	}
	if len(s.PivotTables()) > 0 {
		w.lose("pivot-tables", "pivot tables are written as their cells")
	}

	// Columns.
	columns := map[int]spreadsheet.Column{}
	lastColumn := maxCol
	for c := range s.Columns() {
		columns[c.Number()] = c
		lastColumn = max(lastColumn, c.Number())
	}
	for _, p := range spans {
		if p.g.To.Column < spreadsheet.MaxColumns {
			lastColumn = max(lastColumn, p.g.To.Column)
		} else {
			lastColumn = spreadsheet.MaxColumns
		}
	}

	titleRows, titleCols := printTitles(s.Name(), names)
	style, master, err := w.pageSetup(s)
	if err != nil {
		return err
	}
	properties := ""
	attributes := []string{"table:display", "", "style:writing-mode", "", "table:tab-color", ""}
	if s.Visibility() != spreadsheet.Visible {
		attributes[1] = "false"
	}
	if s.View().RightToLeft {
		attributes[3] = "rl-tb"
	}
	attributes[5] = w.s.color(s.View().TabColor)
	properties = element("style:table-properties", "", attributes...)
	if properties != "<style:table-properties/>" || master != "Default" {
		style = w.s.sized("table", "ta", properties, master)
	}
	_, protected := s.Protection()
	key, hasKey := bridge.GetPasswordKey(s)
	if protected && s.HasPassword() && !hasKey {
		w.lose("passwords", "protection is written without its password")
	}
	print := []string{}
	for _, g := range s.PrintArea() {
		print = append(print, odfAddress(s.Name(), g, false))
	}
	out.WriteString(`<table:table table:name="` + escape(s.Name()) + `"`)
	if style != "" {
		out.WriteString(` table:style-name="` + style + `"`)
	}
	if protected {
		out.WriteString(` table:protected="true"`)
		if hasKey {
			out.WriteString(protectionKey(key))
		}
	}
	if len(print) > 0 {
		out.WriteString(` table:print-ranges="` + escape(strings.Join(print, " ")) + `"`)
	}
	out.WriteString(">")
	setup := s.PageSetup()
	rowBreaks, colBreaks := map[int]bool{}, map[int]bool{}
	for _, n := range setup.RowBreaks {
		if n > 0 && n < spreadsheet.MaxRows {
			rowBreaks[n+1] = true
			row(n + 1)
		}
	}
	for _, n := range setup.ColumnBreaks {
		if n > 0 && n < spreadsheet.MaxColumns {
			colBreaks[n+1] = true
			lastColumn = max(lastColumn, n+1)
		}
	}
	if _, p := s.Protection(); p {
		w.tableProtection(out, s)
	}
	w.columns(out, columns, lastColumn, titleCols, colBreaks)
	w.rows(out, s, rows, spans, extras, columns, titleRows, rowBreaks)
	out.WriteString(w.names(names, s.Name()))
	w.conditionalFormats(out, s)
	out.WriteString("</table:table>")
	return nil
}

// printTitles reads the rows and columns that repeat on every page from the
// name that holds them (ECMA-376 Part 1, 18.2.5).
func printTitles(sheet string, names []spreadsheet.DefinedName) (rows, cols [2]int) {
	for _, n := range names {
		if n.Name != "_xlnm.Print_Titles" || !strings.EqualFold(n.Sheet, sheet) {
			continue
		}
		f, err := calc.Parse("(" + n.Formula + ")")
		if err != nil {
			continue
		}
		calc.Walk(f.Root, func(n calc.Node) bool {
			if ref, ok := n.(*calc.RefNode); ok {
				switch ref.Shape {
				case calc.RefRows:
					rows = [2]int{ref.From.Row, ref.To.Row}
				case calc.RefColumns:
					cols = [2]int{ref.From.Column, ref.To.Column}
				}
			}
			return true
		})
	}
	return rows, cols
}

// grouping opens and closes the groups and the header wrapper around rows or
// columns.
type grouping struct {
	out    *strings.Builder
	kind   string // "row" or "column"
	open   []bool // whether each open group is closed up
	header bool
}

func (g *grouping) set(level int, collapsed, header bool) {
	if g.header && (!header || level != len(g.open)) {
		g.out.WriteString("</table:table-header-" + g.kind + "s>")
		g.header = false
	}
	for len(g.open) > level {
		g.out.WriteString("</table:table-" + g.kind + "-group>")
		g.open = g.open[:len(g.open)-1]
	}
	for len(g.open) < level {
		g.out.WriteString("<table:table-" + g.kind + "-group")
		if collapsed {
			g.out.WriteString(` table:display="false"`)
		}
		g.out.WriteString(">")
		g.open = append(g.open, collapsed)
	}
	if header && !g.header {
		g.out.WriteString("<table:table-header-" + g.kind + "s>")
		g.header = true
	}
}

func repeated(local string, n int) string {
	if n <= 1 {
		return ""
	}
	return ` table:` + local + `="` + itoa(n) + `"`
}

func (w *writer) columns(out *strings.Builder, columns map[int]spreadsheet.Column, last int, titles [2]int, breaks map[int]bool) {
	g := grouping{out: out, kind: "column"}
	type column struct {
		xml           string
		level         int
		closed, title bool
	}
	describe := func(n int) column {
		var d column
		attrs := ""
		c, ok := columns[n]
		points, before := "", ""
		if ok {
			if width, set := c.WidthChars(); set {
				// A digit of the standard font is 7 pixels, a pixel 0.75 points.
				points = strconv.FormatFloat(math.Round(width*7*75)/100, 'f', -1, 64) + "pt"
			}
		}
		if breaks[n] {
			before = "page"
		}
		if points+before != "" {
			name := w.s.sized("table-column", "co", element("style:table-column-properties", "", "style:column-width", points,
				"fo:break-before", before), "")
			attrs += ` table:style-name="` + name + `"`
		}
		if ok {
			if c.Hidden() {
				attrs += ` table:visibility="collapse"`
			}
			if id, ok := c.StyleIndex(); ok && id != 0 {
				attrs += ` table:default-cell-style-name="` + w.s.cell(id) + `"`
			}
			d.level = c.OutlineLevel()
			d.closed = c.Hidden()
		}
		d.title = titles[0] > 0 && n >= titles[0] && n <= titles[1]
		d.xml = attrs
		return d
	}
	for n := 1; n <= last; {
		d := describe(n)
		end := n + 1
		for end <= last && describe(end) == d {
			end++
		}
		g.set(d.level, d.closed, d.title)
		out.WriteString("<table:table-column" + repeated("number-columns-repeated", end-n) + d.xml + "/>")
		n = end
	}
	g.set(0, false, false)
}

func (w *writer) rows(out *strings.Builder, s *spreadsheet.Sheet, rows map[int]*rowContent, spans []span,
	extras map[spreadsheet.Ref]*extra, columns map[int]spreadsheet.Column, titles [2]int, pages map[int]bool) {
	// Rows alike stand between these.
	breaks := []int{1}
	add := func(n int) {
		if n >= 1 && n <= spreadsheet.MaxRows {
			breaks = append(breaks, n)
		}
	}
	last := 1
	for n := range rows {
		add(n)
		add(n + 1)
		last = max(last, n)
	}
	for _, p := range spans {
		add(p.g.From.Row)
		add(p.g.From.Row + 1)
		add(p.g.To.Row + 1)
		last = max(last, p.g.To.Row)
	}
	if titles[0] > 0 {
		add(titles[0])
		add(titles[1] + 1)
		last = max(last, titles[1])
	}
	add(last + 1)
	slices.Sort(breaks)
	breaks = slices.Compact(breaks)
	slices.SortStableFunc(spans, func(a, b span) int { return cmp.Compare(a.g.From.Row, b.g.From.Row) })

	g := grouping{out: out, kind: "row"}
	var active []span
	next := 0
	var pending string // the row element being repeated
	var pendingLevel int
	var pendingClosed, pendingTitle bool
	times := 0
	// A column filled with one value makes many rows alike: the body of such a
	// row is written once and used for those that follow.
	var plain *rowContent
	var plainBody string
	var plainStyled bool
	flush := func() {
		if times == 0 {
			return
		}
		g.set(pendingLevel, pendingClosed, pendingTitle)
		open, body, _ := strings.Cut(pending, "\x00")
		out.WriteString("<table:table-row" + repeated("number-rows-repeated", times) + open + ">" + body + "</table:table-row>")
		times = 0
	}
	for i, from := range breaks {
		if from > last {
			break
		}
		to := last + 1
		if i+1 < len(breaks) {
			to = breaks[i+1]
		}
		for next < len(spans) && spans[next].g.From.Row <= from {
			active = append(active, spans[next])
			next++
		}
		active = slices.DeleteFunc(active, func(p span) bool { return p.g.To.Row < from })

		r := s.Row(from)
		level, closed := r.OutlineLevel(), r.Hidden()
		title := titles[0] > 0 && from >= titles[0] && from <= titles[1]
		var open strings.Builder
		height, sized := r.HeightPoints()
		if sized || pages[from] {
			points, optimal, before := "", "", ""
			if sized {
				points, optimal = strconv.FormatFloat(height, 'f', -1, 64)+"pt", "false"
			}
			if pages[from] {
				before = "page"
			}
			properties := element("style:table-row-properties", "", "style:row-height", points,
				"style:use-optimal-row-height", optimal, "fo:break-before", before)
			open.WriteString(` table:style-name="` + w.s.sized("table-row", "ro", properties, "") + `"`)
		}
		if r.Hidden() {
			open.WriteString(` table:visibility="collapse"`)
		}
		rowStyle, styled := r.StyleIndex()
		if styled && rowStyle != 0 {
			open.WriteString(` table:default-cell-style-name="` + w.s.cell(rowStyle) + `"`)
		}
		content, rowStyled := rows[from], styled && rowStyle != 0
		// Merged cells, validations, comments and the like make a row's body
		// depend on where it stands.
		alone := len(active) == 0 && len(extras) == 0
		body := plainBody
		if !alone || content == nil || plain == nil || rowStyled != plainStyled || !slices.EqualFunc(content.cells, plain.cells, sameContent) {
			body = w.rowBody(content, from, active, extras, columns, rowStyled)
			if alone {
				plain, plainBody, plainStyled = content, body, rowStyled
			}
		}
		element := open.String() + "\x00" + body
		if times > 0 && (element != pending || level != pendingLevel || closed != pendingClosed || title != pendingTitle) {
			flush()
		}
		pending, pendingLevel, pendingClosed, pendingTitle = element, level, closed, title
		times += to - from
	}
	flush()
	g.set(0, false, false)
}

// rowBody writes the cells of a row.
// sameContent reports that two cells of one column are written alike. Only
// numbers, booleans and blanks without a formula are compared.
func sameContent(a, b spreadsheet.Cell) bool {
	if a.Ref().Column != b.Ref().Column || a.StyleIndex() != b.StyleIndex() {
		return false
	}
	v := a.Value()
	if v.Type != spreadsheet.Number && v.Type != spreadsheet.Bool && v.Type != spreadsheet.Empty || v != b.Value() {
		return false
	}
	_, f := a.Formula()
	_, g := b.Formula()
	return !f && !g
}

func (w *writer) rowBody(r *rowContent, number int, active []span, extras map[spreadsheet.Ref]*extra,
	columns map[int]spreadsheet.Column, rowStyled bool) string {
	var cells []spreadsheet.Cell
	if r != nil {
		cells = r.cells
		slices.SortFunc(cells, func(a, b spreadsheet.Cell) int { return a.Ref().Column - b.Ref().Column })
	}
	// The columns where something starts or ends.
	var marks []int
	for _, c := range cells {
		marks = append(marks, c.Ref().Column, c.Ref().Column+1)
	}
	for _, p := range active {
		marks = append(marks, p.g.From.Column, p.g.To.Column+1)
		if p.name == "" && p.g.From.Row == number {
			marks = append(marks, p.g.From.Column+1)
		}
	}
	if len(marks) == 0 {
		return "<table:table-cell/>"
	}
	marks = append(marks, 1)
	slices.Sort(marks)
	marks = slices.Compact(marks)

	var out strings.Builder
	var previous, element string
	times := 0
	flush := func() {
		if times > 0 {
			name, rest, _ := strings.Cut(previous, "\x00")
			out.WriteString("<" + name + repeated("number-columns-repeated", times) + rest)
		}
		times = 0
	}
	at := 0
	for i := 0; i+1 < len(marks); i++ {
		from, to := marks[i], marks[i+1]
		for at < len(cells) && cells[at].Ref().Column < from {
			at++
		}
		name, attrs, inner, validation := "table:table-cell", "", "", ""
		for _, p := range active {
			if from < p.g.From.Column || from > p.g.To.Column {
				continue
			}
			if p.name != "" {
				validation = p.name
			} else if number != p.g.From.Row || from != p.g.From.Column {
				name = "table:covered-table-cell"
			}
		}
		style := ""
		if at < len(cells) && cells[at].Ref().Column == from {
			c := cells[at]
			x := extras[c.Ref()]
			if x == nil {
				x = &extra{}
			}
			attrs, inner = w.cell(c, x)
			if x.spanRows > 0 {
				attrs = ` table:number-columns-spanned="` + itoa(x.spanCols) + `" table:number-rows-spanned="` + itoa(x.spanRows) + `"` + attrs
			}
			id := c.StyleIndex()
			column, ok := columns[from]
			inherited := rowStyled
			if ok {
				if _, styled := column.StyleIndex(); styled {
					inherited = true
				}
			}
			if id != 0 || inherited && c.Exists() {
				style = w.s.cell(id)
			}
		}
		if style != "" {
			attrs = ` table:style-name="` + style + `"` + attrs
		}
		if validation != "" {
			attrs += ` table:content-validation-name="` + validation + `"`
		}
		if inner == "" {
			element = name + "\x00" + attrs + "/>"
		} else {
			element = name + "\x00" + attrs + ">" + inner + "</" + name + ">"
		}
		if times > 0 && element != previous {
			flush()
		}
		previous = element
		if strings.Contains(attrs, "-spanned=") {
			times++
			flush()
			continue
		}
		times += to - from
	}
	flush()
	return out.String()
}

// tableProtection says which cells of a protected table can be selected,
// with LibreOffice's element.
func (w *writer) tableProtection(out *strings.Builder, s *spreadsheet.Sheet) {
	p, _ := s.Protection()
	if !p.NoSelectLocked && !p.NoSelectUnlocked {
		return
	}
	out.WriteString(element("loext:table-protection", "", "loext:select-protected-cells", strconv.FormatBool(!p.NoSelectLocked),
		"loext:select-unprotected-cells", strconv.FormatBool(!p.NoSelectUnlocked)))
}

// drawings writes the pictures of a sheet as frames in their first cells.
func (w *writer) drawings(s *spreadsheet.Sheet, at func(spreadsheet.Ref) *extra) error {
	ref := s.Node().Child(nsMain, "drawing")
	if ref.IsZero() || s.Part() == nil {
		return nil
	}
	lost := func() { w.lose("drawings", "a drawing cannot be read") }
	id, _ := ref.Attr(nsRel, "id")
	rels, err := s.Part().Relationships()
	if err != nil {
		lost()
		return nil
	}
	rel, ok := rels.ByID(id)
	if !ok || rel.External || rels.Part(rel) == nil {
		lost()
		return nil
	}
	part := rels.Part(rel)
	data, err := part.Data()
	if err != nil {
		return err
	}
	doc, err := markup.Parse(data, markup.WithLimits(w.c.lim))
	if err != nil {
		lost()
		return nil
	}
	related, err := part.Relationships()
	if err != nil {
		lost()
		return nil
	}
	count := 0
	for n := range doc.Root().Elements() {
		a, ok := drawing.ParseSheetAnchor(n)
		if !ok {
			// An anchor offered only as markup alternatives, as for a slicer
			// or a newer kind of chart.
			if n.LocalName() == "AlternateContent" {
				w.lose("charts", "charts are left out")
			}
			continue
		}
		if extendedChart(n) {
			w.lose("chart-types", "a chart of a kind OpenDocument does not have, such as a waterfall or a treemap, is left out")
			continue
		}
		object := drawing.SheetObject(n)
		switch object.LocalName() {
		case "pic":
		case "graphicFrame":
			if err := w.chart(s, part, object, a, at); err != nil {
				return err
			}
			continue
		default:
			w.lose("shapes", "drawn shapes are left out")
			continue
		}
		var blip, name markup.Node
		var cx, cy int64
		for d := range object.Descendants() {
			switch d.LocalName() {
			case "blip":
				blip = d
			case "cNvPr":
				name = d
			case "ext":
				if v, ok := d.Attr("", "cx"); ok && d.Parent().LocalName() == "xfrm" {
					cx, _ = strconv.ParseInt(v, 10, 64)
					h, _ := d.Attr("", "cy")
					cy, _ = strconv.ParseInt(h, 10, 64)
				}
			}
		}
		embed, _ := blip.Attr(nsRel, "embed")
		image, ok := related.ByID(embed)
		if !ok || image.External || related.Part(image) == nil || count >= maxItems {
			w.lose("pictures", "a picture that is linked or missing is left out")
			continue
		}
		media := related.Part(image)
		pixels, err := media.Data()
		if err != nil {
			return err
		}
		count++
		target, ok := w.filed[media.Name()]
		if !ok {
			ext := media.Name()[strings.LastIndexByte(media.Name(), '.')+1:]
			if pictureTypes[strings.ToLower(ext)] == "" {
				w.lose("pictures", "a picture of an unknown type is left out")
				continue
			}
			target = "Pictures/image" + itoa(len(w.files)+1) + "." + strings.ToLower(ext)
			w.filed[media.Name()] = target
			w.files = append(w.files, file{target, media.ContentType(), pixels})
		}
		from := spreadsheet.Ref{Row: a.From.Row + 1, Column: a.From.Column + 1}
		if a.Kind == drawing.AbsoluteAnchor || !from.Valid() {
			from = spreadsheet.Ref{Row: 1, Column: 1}
			w.lose("picture-positions", "a picture placed on the sheet is put at its first cell")
		}
		if a.Extent.CX > 0 && a.Extent.CY > 0 {
			cx, cy = int64(a.Extent.CX), int64(a.Extent.CY)
		}
		if cx <= 0 || cy <= 0 {
			cx, cy = 914400, 914400
			w.lose("picture-sizes", "a picture without a size is given one")
		}
		length := func(v int64) string { return strconv.FormatFloat(float64(max(0, v))/12700, 'f', -1, 64) + "pt" }
		title, _ := name.Attr("", "name")
		description, _ := name.Attr("", "descr")
		body := element("draw:image", "", "xlink:href", target, "xlink:type", "simple", "xlink:show", "embed", "xlink:actuate", "onLoad")
		if description != "" {
			body += "<svg:desc>" + escape(description) + "</svg:desc>"
		}
		x := at(from)
		x.frames.WriteString(element("draw:frame", body, "draw:name", title, "svg:x", length(int64(a.From.ColumnOffset)),
			"svg:y", length(int64(a.From.RowOffset)), "svg:width", length(cx), "svg:height", length(cy)))
	}
	return nil
}

var odfOperators = map[string]string{"lessThan": "<", "lessThanOrEqual": "<=", "equal": "=", "notEqual": "!=",
	"greaterThanOrEqual": ">=", "greaterThan": ">"}

// operand writes a formula of a condition.
func (w *writer) operand(text string) string {
	return strings.TrimPrefix(w.formula(text), "of:=")
}

func (w *writer) addValidation(sheet string, v spreadsheet.Validation) string {
	w.validation++
	name := "val" + itoa(w.validation)
	condition := ""
	subject := "cell-content"
	prefix := ""
	switch v.Type {
	case "list":
		if f := v.Formula1; len(f) >= 2 && f[0] == '"' && f[len(f)-1] == '"' {
			items := strings.Split(strings.ReplaceAll(f[1:len(f)-1], `""`, `"`), ",")
			for i, item := range items {
				items[i] = `"` + strings.ReplaceAll(item, `"`, `""`) + `"`
			}
			condition = "cell-content-is-in-list(" + strings.Join(items, ";") + ")"
		} else {
			condition = "cell-content-is-in-list(" + w.operand(f) + ")"
		}
	case "custom":
		condition = "is-true-formula(" + w.operand(v.Formula1) + ")"
	case "whole", "decimal", "date", "time", "textLength":
		switch v.Type {
		case "textLength":
			subject = "cell-content-text-length"
		case "whole", "decimal":
			prefix = "cell-content-is-" + v.Type + "-number() and "
		default:
			prefix = "cell-content-is-" + v.Type + "() and "
		}
		switch op := cmp.Or(v.Operator, "between"); op {
		case "between":
			condition = subject + "-is-between(" + w.operand(v.Formula1) + "," + w.operand(v.Formula2) + ")"
		case "notBetween":
			condition = subject + "-is-not-between(" + w.operand(v.Formula1) + "," + w.operand(v.Formula2) + ")"
		default:
			condition = subject + "()" + odfOperators[op] + w.operand(v.Formula1)
		}
		condition = prefix + condition
	}
	base := ""
	if condition != "" {
		condition = "of:" + condition
		if len(v.Ranges) > 0 {
			base = quoteSheet(sheet) + "." + v.Ranges[0].From.String()
		}
	}
	var inner string
	list := ""
	if v.HideDropDown {
		list = "none"
	}
	message := func(local, title, text string, shown bool, kind string) {
		if title == "" && text == "" && !shown {
			return
		}
		body := ""
		if text != "" {
			body = paragraphs(plain(text))
		}
		inner += element("table:"+local, body, "table:title", title, "table:display", strconv.FormatBool(shown),
			"table:message-type", kind)
	}
	message("help-message", v.PromptTitle, v.Prompt, v.ShowPrompt, "")
	message("error-message", v.ErrorTitle, v.Error, v.ShowError, cmp.Or(v.ErrorStyle, "stop"))
	empty := ""
	if !v.AllowBlank {
		empty = "false"
	}
	w.validations.WriteString(element("table:content-validation", inner, "table:name", name, "table:condition", condition,
		"table:base-cell-address", base, "table:allow-empty-cell", empty, "table:display-list", list))
	return name
}

var thresholdNames = map[string]string{"min": "minimum", "max": "maximum", "num": "number", "percent": "percent",
	"percentile": "percentile", "formula": "formula"}

func (w *writer) threshold(element_ string, t spreadsheet.Threshold, color string) string {
	value := t.Value
	switch t.Type {
	case "min", "max":
		value = "0"
	default:
		value = w.operand(value)
	}
	return element("calcext:"+element_, "", "calcext:value", value, "calcext:type", thresholdNames[t.Type],
		"calcext:color", color)
}

// conditionalFormats writes them as LibreOffice does, which a map of a cell
// style cannot say.
func (w *writer) conditionalFormats(out *strings.Builder, s *spreadsheet.Sheet) {
	var all strings.Builder
	for _, f := range s.ConditionalFormats() {
		if len(f.Ranges) == 0 {
			continue
		}
		var targets []string
		for _, g := range f.Ranges {
			name := quoteSheet(s.Name())
			t := name + "." + g.From.String()
			if g.To != g.From {
				t += ":" + name + "." + g.To.String()
			}
			targets = append(targets, t)
		}
		base := quoteSheet(s.Name()) + "." + f.Ranges[0].From.String()
		var rules strings.Builder
		for _, r := range f.Rules {
			rules.WriteString(w.rule(r, base))
		}
		if rules.Len() > 0 {
			all.WriteString(element("calcext:conditional-format", rules.String(), "calcext:target-range-address",
				strings.Join(targets, " ")))
		}
	}
	if all.Len() > 0 {
		out.WriteString("<calcext:conditional-formats>" + all.String() + "</calcext:conditional-formats>")
	}
}

func (w *writer) rule(r spreadsheet.ConditionalRule, base string) string {
	condition := func(value string) string {
		return element("calcext:condition", "", "calcext:apply-style-name", w.s.differential(r.Style),
			"calcext:value", value, "calcext:base-cell-address", base)
	}
	quoted := `"` + strings.ReplaceAll(r.Text, `"`, `""`) + `"`
	switch r.Type {
	case "cellIs":
		switch {
		case (r.Operator == "between" || r.Operator == "notBetween") && len(r.Formulas) == 2:
			name := "between("
			if r.Operator == "notBetween" {
				name = "not-between("
			}
			return condition(name + w.operand(r.Formulas[0]) + "," + w.operand(r.Formulas[1]) + ")")
		case odfOperators[r.Operator] != "" && len(r.Formulas) == 1:
			return condition(odfOperators[r.Operator] + w.operand(r.Formulas[0]))
		}
	case "expression":
		if len(r.Formulas) == 1 {
			return condition("formula-is(" + w.operand(r.Formulas[0]) + ")")
		}
	case "uniqueValues":
		return condition("unique")
	case "duplicateValues":
		return condition("duplicate")
	case "aboveAverage":
		word := "above"
		if r.Below {
			word = "below"
		}
		if r.OrEqual {
			word += "-equal"
		}
		if r.StdDev != 0 {
			w.lose("conditional-formats", "a condition over standard deviations is written without them")
		}
		return condition(word + "-average")
	case "top10":
		word := "top"
		if r.Bottom {
			word = "bottom"
		}
		if r.Percent {
			word += "-percent("
		} else {
			word += "-elements("
		}
		return condition(word + itoa(r.Rank) + ")")
	case "beginsWith":
		return condition("begins-with(" + quoted + ")")
	case "endsWith":
		return condition("ends-with(" + quoted + ")")
	case "containsText":
		return condition("contains-text(" + quoted + ")")
	case "notContainsText":
		return condition("not-contains-text(" + quoted + ")")
	case "timePeriod":
		for name, period := range periods {
			if period == r.TimePeriod {
				return element("calcext:date-is", "", "calcext:style", w.s.differential(r.Style), "calcext:date", name)
			}
		}
	case "colorScale":
		var x strings.Builder
		for _, stop := range r.ColorScale {
			x.WriteString(w.threshold("color-scale-entry", stop.At, w.s.color(stop.Color)))
		}
		return element("calcext:color-scale", x.String())
	case "dataBar":
		if r.DataBar != nil {
			return element("calcext:data-bar", w.threshold("formatting-entry", r.DataBar.Min, "")+
				w.threshold("formatting-entry", r.DataBar.Max, ""), "calcext:positive-color", w.s.color(r.DataBar.Color))
		}
	case "iconSet":
		if r.IconSet != nil {
			var x strings.Builder
			for _, p := range r.IconSet.Points {
				x.WriteString(w.threshold("formatting-entry", p, ""))
			}
			return element("calcext:icon-set", x.String(), "calcext:icon-set-type", cmp.Or(r.IconSet.Name, "3TrafficLights1"))
		}
	}
	w.lose("conditional-formats", "a kind of condition that OpenDocument applications lack is left out")
	return ""
}

var headerElements = map[byte]string{'P': "<text:page-number>1</text:page-number>", 'N': "<text:page-count>1</text:page-count>",
	'D': "<text:date/>", 'T': "<text:time/>", 'A': "<text:sheet-name>?</text:sheet-name>", 'F': "<text:file-name/>"}

// header writes the codes of a header (ECMA-376 Part 1, 18.3.1.46) as the
// three regions of OpenDocument.
func (w *writer) header(code string) string {
	var regions [3]strings.Builder
	region := 1
	for i := 0; i < len(code); i++ {
		c := code[i]
		if c != '&' || i+1 == len(code) {
			if c == '\n' {
				regions[region].WriteString("<text:line-break/>")
			} else {
				j := i + 1
				for j < len(code) && code[j] != '&' && code[j] != '\n' {
					j++
				}
				regions[region].WriteString(escape(code[i:j]))
				i = j - 1
			}
			continue
		}
		i++
		switch n := code[i]; {
		case n == 'L':
			region = 0
		case n == 'C':
			region = 1
		case n == 'R':
			region = 2
		case n == '&':
			regions[region].WriteString("&amp;")
		case headerElements[n] != "":
			regions[region].WriteString(headerElements[n])
		default:
			w.lose("header-formats", "the fonts and pictures of headers and footers are left out")
			switch {
			case n == '"':
				for i+1 < len(code) && code[i+1] != '"' {
					i++
				}
				i++
			case n == 'K':
				i = min(i+6, len(code)-1)
			case n >= '0' && n <= '9':
				for i+1 < len(code) && code[i+1] >= '0' && code[i+1] <= '9' {
					i++
				}
			}
		}
	}
	var out strings.Builder
	for i, name := range [...]string{"left", "center", "right"} {
		if regions[i].Len() > 0 {
			out.WriteString("<style:region-" + name + "><text:p>" + regions[i].String() + "</text:p></style:region-" + name + ">")
		}
	}
	return out.String()
}

// pageSetup writes the page layout and master page of a sheet and returns the
// master page's name.
func (w *writer) pageSetup(s *spreadsheet.Sheet) (style, master string, err error) {
	p := s.PageSetup()
	if p.Orientation == "" && p.PaperSize == 0 && p.Margins == nil && p.Header == "" && p.Footer == "" &&
		p.ScalePercent == 0 && !p.FitToPage && !p.PrintGridLines && !p.PrintHeadings && !p.CenterHorizontally && !p.CenterVertically {
		return "", "Default", nil
	}
	w.pages++
	layout, master := "pm"+itoa(w.pages), "mp"+itoa(w.pages)
	width, height := "", ""
	for _, size := range paperSizes {
		if size.code == p.PaperSize || p.PaperSize == 0 && size.code == 1 && p.Orientation == "landscape" {
			a, b := size.width, size.height
			if p.Orientation == "landscape" {
				a, b = b, a
			}
			width, height = strconv.FormatFloat(a, 'f', -1, 64)+"pt", strconv.FormatFloat(b, 'f', -1, 64)+"pt"
		}
	}
	m := spreadsheet.PageMargins{Left: 0.7, Right: 0.7, Top: 0.75, Bottom: 0.75, Header: 0.3, Footer: 0.3}
	if p.Margins != nil {
		m = *p.Margins
	}
	inches := func(v float64) string { return strconv.FormatFloat(math.Round(v*10000)/10000, 'f', -1, 64) + "in" }
	top, bottom := m.Top, m.Bottom
	band := func(local, code string, margin, inner float64) (style, page string) {
		if code == "" {
			return element("style:"+local+"-style", ""), `<style:` + local + ` style:display="false"/>`
		}
		properties := element("style:header-footer-properties", "", "svg:height", inches(max(0, margin-inner)))
		return element("style:"+local+"-style", properties), "<style:" + local + ">" + w.header(code) + "</style:" + local + ">"
	}
	headerStyle, header := band("header", p.Header, m.Top, m.Header)
	footerStyle, footer := band("footer", p.Footer, m.Bottom, m.Footer)
	if p.Header != "" {
		top = min(m.Header, m.Top)
	}
	if p.Footer != "" {
		bottom = min(m.Footer, m.Bottom)
	}
	centering := ""
	switch {
	case p.CenterHorizontally && p.CenterVertically:
		centering = "both"
	case p.CenterHorizontally:
		centering = "horizontal"
	case p.CenterVertically:
		centering = "vertical"
	}
	print := "charts drawings objects zero-values"
	if p.PrintGridLines {
		print += " grid"
	}
	if p.PrintHeadings {
		print += " headers"
	}
	scale, fitX, fitY := "", "", ""
	switch {
	case p.FitToPage:
		fitX, fitY = itoa(p.FitToWidth), itoa(p.FitToHeight)
	case p.ScalePercent != 0:
		scale = itoa(p.ScalePercent) + "%"
	}
	properties := element("style:page-layout-properties", "", "fo:page-width", width, "fo:page-height", height,
		"style:print-orientation", p.Orientation, "fo:margin-left", inches(m.Left), "fo:margin-right", inches(m.Right),
		"fo:margin-top", inches(top), "fo:margin-bottom", inches(bottom), "style:table-centering", centering,
		"style:print", print, "style:scale-to", scale, "style:scale-to-X", fitX, "style:scale-to-Y", fitY)
	w.layouts.WriteString(element("style:page-layout", properties+headerStyle+footerStyle, "style:name", layout))
	w.masters.WriteString(element("style:master-page", header+footer, "style:name", master, "style:page-layout-name", layout))
	return "", master, nil
}

// metadata copies the properties of the workbook to meta.xml.
func (w *writer) metadata(p *odf.Package) error {
	props, err := w.wb.Properties()
	if err != nil {
		return err
	}
	get := func(f docprops.Field) string {
		v, _ := props.Get(f)
		return v
	}
	m := odf.Metadata{
		Title: get(docprops.Title), Subject: get(docprops.Subject), Description: get(docprops.Description),
		InitialCreator: get(docprops.Creator), Creator: get(docprops.LastModifiedBy), Language: get(docprops.Language),
		Generator: get(docprops.Application),
	}
	for _, k := range strings.FieldsFunc(get(docprops.Keywords), func(r rune) bool { return r == ',' || r == ';' }) {
		if k = strings.TrimSpace(k); k != "" {
			m.Keywords = append(m.Keywords, k)
		}
	}
	date := func(f docprops.Field) string {
		if t, ok := props.Time(f); ok {
			return t.UTC().Format("2006-01-02T15:04:05Z")
		}
		return ""
	}
	m.Created, m.Modified = date(docprops.Created), date(docprops.Modified)
	for name := range props.CustomNames() {
		value, ok := props.Custom(name)
		if !ok {
			continue
		}
		u := odf.UserProperty{Name: name}
		switch v := value.(type) {
		case bool:
			u.Type, u.Value = "boolean", strconv.FormatBool(v)
		case int64:
			u.Type, u.Value = "float", strconv.FormatInt(v, 10)
		case float64:
			u.Type, u.Value = "float", strconv.FormatFloat(v, 'g', -1, 64)
		case time.Time:
			u.Type, u.Value = "date", v.UTC().Format("2006-01-02T15:04:05Z")
		case string:
			u.Value = v
		}
		m.UserDefined = append(m.UserDefined, u)
	}
	return p.SetMetadata(m)
}

func protectionKey(k bridge.PasswordKey) string {
	algorithm := "http://www.w3.org/2000/09/xmldsig#sha1"
	if k.Algorithm == "SHA-256" {
		algorithm = "http://www.w3.org/2001/04/xmlenc#sha256"
	}
	return ` table:protection-key="` + base64.StdEncoding.EncodeToString(k.Digest) + `" table:protection-key-digest-algorithm="` + algorithm + `"`
}
