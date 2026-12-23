package pages

import (
	"recursiveai.org/go/onedocument/layout"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/markup"
)

// maxPasses bounds the times a document is laid out to settle the values that
// depend on where things land.
const maxPasses = 5

// factKey names a value that depends on the layout.
type factKey struct {
	what string
	node markup.Node
	n    int
}

// assumption is a value a pass used, and how to read what it should have been
// off the pages the pass made.
type assumption struct {
	value string
	now   func(*pageMap) string
}

// pageMap says on which page, counted from 0, each paragraph starts and each
// run that something asks about stands. It is all of a page that is kept for
// the next pass.
type pageMap struct {
	res   *Result
	paras map[markup.Node]int
	runs  map[markup.Node]int
	// wanted are the runs whose page is asked for; each is known before the
	// run is placed.
	wanted map[markup.Node]bool
	// notes are the marks of the notes by these pages, worked out on first use.
	notes []string
	// styled is what each STYLEREF field can show, by page.
	styled map[markup.Node][]placedText
}

func newPageMap(res *Result, wanted map[markup.Node]bool) *pageMap {
	return &pageMap{res: res, wanted: wanted, paras: map[markup.Node]int{}, runs: map[markup.Node]int{}}
}

// add notes what stands on page i. Pages are added in order, and an emptied
// one adds nothing.
func (m *pageMap) add(i int, p *Page) {
	lines := func(lines []*layout.Line) {
		for _, l := range lines {
			if p, ok := l.Source.(document.Paragraph); ok {
				if _, seen := m.paras[p.Node()]; !seen {
					m.paras[p.Node()] = i
				}
			}
			for _, r := range l.Runs {
				if run, ok := r.Source.(document.Run); ok && !run.IsZero() && m.wanted[run.Node()] {
					if _, ok := m.runs[run.Node()]; !ok {
						m.runs[run.Node()] = i
					}
				}
			}
		}
	}
	// Tables nest no deeper than maxTableDepth.
	var tables func([]*Table)
	tables = func(list []*Table) {
		for _, t := range list {
			for _, r := range t.Rows {
				for _, c := range r.Cells {
					lines(c.Lines)
					tables(c.Tables)
				}
			}
		}
	}
	lines(p.Body)
	tables(p.Tables)
	lines(p.Footnotes)
	tables(p.NoteTables)
	lines(p.Endnotes)
	for _, f := range p.Floats {
		lines(f.Lines)
		tables(f.Tables)
	}
}

// page is the page at i, or nil.
func (m *pageMap) page(i int, ok bool) *Page {
	if !ok || i < 0 || i >= len(m.res.Pages) {
		return nil
	}
	return m.res.Pages[i]
}

// fact returns the value the pass before found under key, or fallback in the
// first, and remembers it to be checked.
func (b *builder) fact(key factKey, fallback string, now func(*pageMap) string) string {
	v, ok := b.prev[key]
	if !ok {
		v = fallback
	}
	b.used[key] = assumption{v, now}
	return v
}

// openField is a complex field whose end has not been read.
type openField struct {
	id                markup.Node
	instr             strings.Builder
	separated, locked bool
	// value replaces the stored result; done says that it has been placed.
	value string
	has   bool
	done  bool
	// font is the font the value has to be set in, "" for the field's own, and
	// inner the fields in the code.
	font  string
	inner []markup.Node
}

// maxInstruction bounds a field code with the results of the fields in it.
const (
	maxInstruction = 1 << 16
	maxNested      = 1000
)

// pageField is the number of the page the field that starts at id is shown on.
func (b *builder) pageField(id markup.Node, code document.FieldCode) string {
	_, switched := code.Switch("*")
	_, picture := code.Switch("#")
	write := func(printed int, own string) string {
		if switched || picture {
			return formatField(printed, code, "decimal")
		}
		return own
	}
	if h := b.header; h != nil {
		b.dynamic = true
		return write(h.printed, h.text)
	}
	shown, para := b.shownRuns, b.para.Node()
	return b.fact(factKey{what: "page", node: id}, "1", func(m *pageMap) string {
		i, found := m.runs[shown[id]]
		if !found {
			// A field in the code of one that shows its stored result has no run
			// of its own: it is on the page its paragraph starts on.
			i, found = m.paras[para]
		}
		if page := m.page(i, found); page != nil {
			return write(page.printed, page.Printed)
		}
		return "1"
	})
}

// formatField writes a number as the switches of a field ask (ECMA-376 Part 1,
// 17.16.4), and else in the format given.
func formatField(n int, code document.FieldCode, format string) string {
	for _, s := range code.Switches {
		if s.Name != "*" {
			continue
		}
		switch s.Value {
		case "roman":
			format = "lowerRoman"
		case "ROMAN", "Roman":
			format = "upperRoman"
		case "alphabetic":
			format = "lowerLetter"
		case "ALPHABETIC", "Alphabetic":
			format = "upperLetter"
		case "Arabic", "arabic":
			format = "decimal"
		}
	}
	out := pageNumber(n, format)
	if picture, ok := code.Switch("#"); ok {
		width := strings.Count(picture, "0")
		out = strconv.Itoa(n)
		if pad := min(width, 32) - len(out); pad > 0 {
			out = strings.Repeat("0", pad) + out
		}
	}
	return out
}

// generated builds the paragraphs that stand for a table of contents, an index
// or a table of authorities, or none where the document has nothing to list or
// the field cannot be built.
func (b *builder) generated(r *rebuild) ([]document.Paragraph, error) {
	var x strings.Builder
	switch r.code.Type {
	case "TOC":
		b.contents(&x, r)
	case "INDEX", "TOA":
		setup := b.a.sections[r.section].Setup()
		width := max(setup.Width-setup.Margins.Left-setup.Margins.Right-setup.Margins.Gutter, 1440)
		list, ok := b.a.fields.List(r.instr, factPages{b}, int(width))
		if !ok {
			b.note("layout.field-skipped")
		}
		x.WriteString(list)
	}
	if x.Len() == 0 {
		return nil, nil
	}
	return b.doc.DetachedParagraphs(x.String())
}

// factPages gives the pages of the pass before, a paragraph at a time.
type factPages struct{ b *builder }

// PageCount is not asked for by a list.
func (factPages) PageCount() int { return 0 }

// PageLabel returns the number printed on the page where a paragraph starts.
func (p factPages) PageLabel(paragraph markup.Node) (string, bool) {
	return p.b.fact(factKey{what: "label", node: paragraph}, "1", func(m *pageMap) string {
		i, found := m.paras[paragraph]
		if page := m.page(i, found); page != nil {
			return page.Printed
		}
		return "1"
	}), true
}

// entry writes one paragraph in the named built-in style, with the text split
// at tabs.
func (b *builder) entry(x *strings.Builder, styleName string, level int, tabStop layout.Length, text string) {
	x.WriteString("<w:p><w:pPr>")
	style, ok := b.doc.Styles().Lookup(styleName, document.ParagraphStyle)
	tabs := false
	if ok {
		x.WriteString(`<w:pStyle w:val="` + markup.Escape(style.ID) + `"/>`)
		tabs = len(style.ParagraphProperties().Tabs) > 0
	}
	// Without a style of its own, an entry ends in a right tab with a dot
	// leader, and each level stands in 11 points further.
	if !tabs && tabStop > 0 {
		x.WriteString(`<w:tabs><w:tab w:val="right" w:leader="dot" w:pos="` + strconv.FormatInt(int64(tabStop/twip), 10) + `"/></w:tabs>`)
	}
	if !ok && level > 1 {
		x.WriteString(`<w:ind w:left="` + strconv.Itoa(220*(level-1)) + `"/>`)
	}
	x.WriteString("</w:pPr><w:r>")
	for i, part := range strings.Split(text, "\t") {
		if i > 0 {
			x.WriteString("<w:tab/>")
		}
		if part != "" {
			x.WriteString(`<w:t xml:space="preserve">` + markup.Escape(part) + "</w:t>")
		}
	}
	x.WriteString("</w:r></w:p>")
}

// levels reads "1-3".
func levels(s string) (from, to int) {
	a, c, ok := strings.Cut(s, "-")
	from, to = number(a), number(c)
	if !ok {
		to = from
	}
	if from < 1 || to < from {
		return 1, 9
	}
	return from, min(to, 9)
}

// contents writes the entries of a table of contents (ECMA-376 Part 1,
// 17.16.5.68): the headings of the levels of \o and \u.
func (b *builder) contents(x *strings.Builder, r *rebuild) {
	from, to := 1, 9
	if v, ok := r.code.Switch("o"); ok && v != "" {
		from, to = levels(v)
	}
	noFrom, noTo := 10, 0
	if v, ok := r.code.Switch("n"); ok {
		noFrom, noTo = 1, 9
		if v != "" {
			noFrom, noTo = levels(v)
		}
	}
	separator, stated := r.code.Switch("p")
	if !stated {
		separator = "\t"
	}
	setup := b.a.sections[r.section].Setup()
	textWidth := twips(setup.Width - setup.Margins.Left - setup.Margins.Right - setup.Margins.Gutter)
	for i, h := range b.a.headings {
		if h.level < from || h.level > to {
			continue
		}
		text := strings.Join(strings.Fields(h.para.Text()), " ")
		if label, ok := h.para.ListLabel(); ok && label.Text != "" && label.Format != "bullet" {
			text = label.Text + "\t" + text
		}
		if h.level < noFrom || h.level > noTo {
			node := h.para.Node()
			page := b.fact(factKey{what: "toc", node: node, n: i}, "1", func(m *pageMap) string {
				i, found := m.paras[node]
				if page := m.page(i, found); page != nil {
					return page.Printed
				}
				return "1"
			})
			text += separator + page
		}
		name := "toc " + strconv.Itoa(h.level)
		b.entry(x, name, h.level, textWidth, text)
	}
}
