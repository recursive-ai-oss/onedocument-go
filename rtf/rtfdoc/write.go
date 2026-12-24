package rtfdoc

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/internal/stop"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/internal/unseal"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/rtf"
)

// Write writes d as RTF and reports what RTF, or this writer, cannot hold.
// Text is written with the formatting that applies to it, so that a reader
// that ignores style sheets shows the same. The output depends only on d. A
// part of d that cannot be parsed is an error, as are errors of w.
func Write(w io.Writer, d *document.Document) (*diag.LossReport, error) {
	return WriteContext(context.Background(), w, d)
}

// WriteContext is [Write], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func WriteContext(ctx context.Context, w io.Writer, d *document.Document) (*diag.LossReport, error) {
	if err := unseal.Refuse(d.Encryption(), "RTF"); err != nil {
		return nil, err
	}
	check := stop.New(ctx)
	w = atomicfile.Writer(ctx, w)
	e := &exporter{d: d, stop: check, loss: &diag.LossReport{}, fontIndex: map[string]int{}, colorIndex: map[document.Color]int{},
		styleNumber: map[string]int{}, listNumber: map[int]int{}, authorIndex: map[string]int{}, authors: []string{"Unknown"},
		marks: map[document.Paragraph][]mark{}, notes: map[[2]int]*document.Story{}, comments: map[int]*document.Comment{}}
	sections, err := d.Sections()
	if err != nil {
		return nil, err
	}
	if err := e.collect(); err != nil {
		return nil, err
	}
	// The body is written first: it says which fonts, colours, lists and
	// authors the tables before it have to hold.
	var body bytes.Buffer
	e.w = rtf.NewWriter(&body)
	_, defaults := d.Styles().Defaults()
	if name, ok := defaults.ASCII.Name.Get(); ok {
		e.font(name)
	} else {
		e.font("Times New Roman")
	}
	for i, s := range sections {
		e.section(s, i, i == len(sections)-1)
	}
	if err := e.w.Close(); err != nil {
		return nil, err
	}
	if err := check.Err(); err != nil {
		return nil, err
	}
	// The style sheet may add fonts and colours too.
	var styles bytes.Buffer
	e.w = rtf.NewWriter(&styles)
	e.styleSheet()
	if err := e.w.Close(); err != nil {
		return nil, err
	}
	var lists bytes.Buffer
	e.w = rtf.NewWriter(&lists)
	e.listTables()
	if err := e.w.Close(); err != nil {
		return nil, err
	}

	out := rtf.NewWriter(w)
	e.w = out
	out.OpenGroup()
	out.WordParam("rtf", 1)
	out.Word("ansi")
	out.WordParam("ansicpg", 1252)
	out.WordParam("uc", 1)
	out.WordParam("deff", 0)
	out.Newline()
	e.fontTable()
	e.colorTable()
	out.Raw(styles.Bytes())
	out.Raw(lists.Bytes())
	if len(e.authors) > 1 {
		out.OpenDestination("revtbl")
		for _, a := range e.authors {
			out.OpenGroup()
			out.Text(a + ";")
			out.CloseGroup()
		}
		out.CloseGroup()
		out.Newline()
	}
	if err := e.info(); err != nil {
		return nil, err
	}
	e.documentFormat(sections)
	out.Raw(body.Bytes())
	out.CloseGroup()
	if err := out.Close(); err != nil {
		return nil, err
	}
	if controls, err := d.ContentControls(); err == nil && len(controls) > 0 {
		e.lose("rtf.content-control", diag.Approximated, "a content control is written as its content")
	}
	return e.loss, nil
}

// WriteFile is [Write] to the file at path, which is replaced in one step and
// only when writing succeeds.
func WriteFile(path string, d *document.Document) (*diag.LossReport, error) {
	return WriteFileContext(context.Background(), path, d)
}

// WriteFileContext is [WriteFile], abandoned with the error of ctx when ctx is
// done. An existing file is then left as it was, and no temporary file
// remains.
func WriteFileContext(ctx context.Context, path string, d *document.Document) (*diag.LossReport, error) {
	return atomicfile.WriteReportContext(ctx, path, func(w io.Writer) (*diag.LossReport, error) { return WriteContext(ctx, w, d) })
}

type exporter struct {
	stop *stop.Check // of a write under a context
	d    *document.Document
	w    *rtf.Writer
	loss *diag.LossReport

	fonts      []string
	fontIndex  map[string]int
	colors     []document.Color
	colorIndex map[document.Color]int

	styleNumber map[string]int // by style id
	styles      []document.Style

	lists      []int // the lists used, in the order of their \ls numbers
	listNumber map[int]int

	authors     []string
	authorIndex map[string]int

	marks    map[document.Paragraph][]mark
	notes    map[[2]int]*document.Story // by kind and id
	comments map[int]*document.Comment

	boxDepth int // text boxes being written, one inside the other
	shown    limits.Repeats
	pictures map[*opc.Part][]byte
}

// mark is the start or end of a bookmark or comment range in a paragraph.
type mark struct {
	offset int
	word   string
	arg    string
}

func (e *exporter) lose(code string, kind diag.LossKind, message string) {
	e.loss.Add(code, kind, diag.Location{}, message)
}

// collect finds what the text refers to.
func (e *exporter) collect() error {
	bookmarks, err := e.d.Bookmarks()
	if err != nil {
		return err
	}
	add := func(from, to document.Position, start, end, arg string) {
		e.marks[from.Paragraph] = append(e.marks[from.Paragraph], mark{from.Offset, start, arg})
		e.marks[to.Paragraph] = append(e.marks[to.Paragraph], mark{to.Offset, end, arg})
	}
	for _, b := range bookmarks {
		if from, to, ok := b.Range(); ok {
			add(from, to, "bkmkstart", "bkmkend", b.Name)
		}
	}
	for _, c := range e.d.Comments() {
		e.comments[c.ID()] = c
		if from, to, ok := c.Range(); ok {
			add(from, to, "atrfstart", "atrfend", num(c.ID()))
		}
	}
	for p := range e.marks {
		slices.SortStableFunc(e.marks[p], func(a, b mark) int { return a.offset - b.offset })
	}
	for k, list := range [2][]*document.Story{e.d.Footnotes(), e.d.Endnotes()} {
		for _, s := range list {
			e.notes[[2]int{k, s.ID()}] = s
		}
	}
	n := 0
	for s := range e.d.Styles().All() {
		if s.Type != document.ParagraphStyle && s.Type != document.CharacterStyle || len(e.styles) >= 4000 {
			continue
		}
		if _, ok := e.styleNumber[s.ID]; ok {
			continue
		}
		if s.Type == document.ParagraphStyle && s.Default {
			e.styleNumber[s.ID] = 0
		} else {
			n++
			e.styleNumber[s.ID] = n
		}
		e.styles = append(e.styles, s)
	}
	return nil
}

func (e *exporter) font(name string) int {
	if i, ok := e.fontIndex[name]; ok {
		return i
	}
	e.fontIndex[name] = len(e.fonts)
	e.fonts = append(e.fonts, name)
	return len(e.fonts) - 1
}

// color returns the index of a colour in the table, 0 for the automatic one.
func (e *exporter) color(c document.Color) int {
	if _, _, _, ok := c.RGB(); !ok {
		return 0
	}
	if i, ok := e.colorIndex[c]; ok {
		return i
	}
	e.colors = append(e.colors, c)
	e.colorIndex[c] = len(e.colors)
	return len(e.colors)
}

func (e *exporter) fontTable() {
	w := e.w
	w.OpenGroup()
	w.Word("fonttbl")
	for i, name := range e.fonts {
		w.OpenGroup()
		w.WordParam("f", i)
		w.Word("fnil")
		w.WordParam("fcharset", 0)
		// A semicolon ends the name.
		w.Text(strings.ReplaceAll(name, ";", "") + ";")
		w.CloseGroup()
	}
	w.CloseGroup()
	w.Newline()
}

func (e *exporter) colorTable() {
	if len(e.colors) == 0 {
		return
	}
	w := e.w
	w.OpenGroup()
	w.Word("colortbl")
	w.Text(";")
	for _, c := range e.colors {
		r, g, b, _ := c.RGB()
		w.WordParam("red", int(r))
		w.WordParam("green", int(g))
		w.WordParam("blue", int(b))
		w.Text(";")
	}
	w.CloseGroup()
	w.Newline()
}

func (e *exporter) info() error {
	p, err := e.d.Properties()
	if err != nil {
		return err
	}
	w := e.w
	var open bool
	start := func() {
		if !open {
			open = true
			w.OpenGroup()
			w.Word("info")
		}
	}
	for _, f := range []struct {
		field   docprops.Field
		word    string
		starred bool
	}{{docprops.Title, "title", false}, {docprops.Subject, "subject", false}, {docprops.Creator, "author", false},
		{docprops.Keywords, "keywords", false}, {docprops.Description, "doccomm", false},
		{docprops.LastModifiedBy, "operator", false}, {docprops.Category, "category", true},
		{docprops.Company, "company", true}, {docprops.Manager, "manager", true}} {
		v, ok := p.Get(f.field)
		if !ok || v == "" {
			continue
		}
		start()
		if f.starred {
			w.OpenDestination(f.word)
		} else {
			w.OpenGroup()
			w.Word(f.word)
		}
		w.Text(v)
		w.CloseGroup()
	}
	for _, f := range []struct {
		field docprops.Field
		word  string
	}{{docprops.Created, "creatim"}, {docprops.Modified, "revtim"}} {
		if t, ok := p.Time(f.field); ok {
			start()
			w.OpenGroup()
			w.Word(f.word)
			w.WordParam("yr", t.Year())
			w.WordParam("mo", int(t.Month()))
			w.WordParam("dy", t.Day())
			w.WordParam("hr", t.Hour())
			w.WordParam("min", t.Minute())
			w.CloseGroup()
		}
	}
	if open {
		w.CloseGroup()
		w.Newline()
	}
	return nil
}

// documentFormat writes the page of the first section as that of the
// document.
func (e *exporter) documentFormat(sections []*document.Section) {
	w := e.w
	if len(sections) > 0 {
		p := sections[0].Setup()
		m := p.Margins
		for _, v := range []struct {
			word string
			n    document.Twips
		}{{"paperw", p.Width}, {"paperh", p.Height}, {"margl", m.Left}, {"margr", m.Right}, {"margt", m.Top}, {"margb", m.Bottom}} {
			w.WordParam(v.word, int(v.n))
		}
	}
	w.WordParam("deftab", int(e.d.DefaultTabStop()))
	w.Word("widowctrl")
	if e.d.EvenAndOddHeaders() {
		w.Word("facingp")
	}
	w.Newline()
}

var breakWords = map[document.SectionType]string{document.NextPage: "sbkpage", document.Continuous: "sbknone",
	document.EvenPage: "sbkeven", document.OddPage: "sbkodd", document.NextColumn: "sbkcol"}

var pageWords = map[string]string{"decimal": "pgndec", "upperRoman": "pgnucrm", "lowerRoman": "pgnlcrm",
	"upperLetter": "pgnucltr", "lowerLetter": "pgnlcltr"}

func (e *exporter) section(s *document.Section, i int, last bool) {
	w := e.w
	p := s.Setup()
	m := p.Margins
	w.Word("sectd")
	if i > 0 || p.Type != document.NextPage {
		w.Word(breakWords[p.Type])
	}
	for _, v := range []struct {
		word string
		n    document.Twips
	}{{"pgwsxn", p.Width}, {"pghsxn", p.Height}, {"marglsxn", m.Left}, {"margrsxn", m.Right}, {"margtsxn", m.Top},
		{"margbsxn", m.Bottom}, {"guttersxn", m.Gutter}, {"headery", m.Header}, {"footery", m.Footer}} {
		w.WordParam(v.word, int(v.n))
	}
	if p.Landscape {
		w.Word("lndscpsxn")
	}
	if p.TitlePage {
		w.Word("titlepg")
	}
	if p.RightToLeft {
		w.Word("rtlsect")
	}
	if p.Columns > 1 {
		w.WordParam("cols", p.Columns)
		w.WordParam("colsx", int(p.ColumnSpace))
		for i, c := range p.Unequal {
			w.WordParam("colno", i+1)
			w.WordParam("colw", int(c.Width))
			w.WordParam("colsr", int(c.Space))
		}
	}
	if n, ok := p.PageNumberStart.Get(); ok {
		w.WordParam("pgnstarts", n)
		w.Word("pgnrestart")
	}
	if word := pageWords[p.PageNumberFormat]; word != "" && p.PageNumberFormat != "decimal" {
		w.Word(word)
	}
	switch p.VerticalAlign {
	case "center":
		w.Word("vertalc")
	case "both":
		w.Word("vertalj")
	case "bottom":
		w.Word("vertalb")
	}
	w.Newline()
	even := e.d.EvenAndOddHeaders()
	for _, side := range []struct {
		name string
		get  func(document.HeaderType) (*document.Story, bool)
	}{{"header", s.OwnHeader}, {"footer", s.OwnFooter}} {
		for _, t := range []document.HeaderType{document.DefaultHeader, document.FirstHeader, document.EvenHeader} {
			st, ok := side.get(t)
			if !ok {
				continue
			}
			suffix := ""
			switch {
			case t == document.FirstHeader:
				suffix = "f"
			case t == document.EvenHeader:
				if !even {
					continue
				}
				suffix = "l"
			case even:
				suffix = "r"
			}
			w.OpenGroup()
			w.Word(side.name + suffix)
			e.blocks(slices.Collect(st.Blocks()), flowContext{})
			w.CloseGroup()
			w.Newline()
		}
	}
	blocks := slices.Collect(s.Blocks())
	e.blocks(blocks, flowContext{section: !last})
	if !last {
		w.Word("sect")
		w.Newline()
	}
}
