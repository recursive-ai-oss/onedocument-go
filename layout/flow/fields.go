package flow

import (
	"recursiveai.org/go/onedocument/layout"
	"slices"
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
}

// evaluate computes the result of a field that starts at the element id in a
// paragraph, ok being false where the stored result is shown.
func (b *builder) evaluate(id markup.Node, instr string, para document.Paragraph) (value string, ok bool) {
	code := document.ParseFieldCode(instr)
	a := b.a
	switch code.Type {
	case "PAGE":
		return b.pageField(id, code), true
	case "NUMPAGES":
		v := b.fact(factKey{what: "numpages"}, "1", func(m *pageMap) string { return strconv.Itoa(len(m.res.Pages)) })
		b.dynamic = true
		return formatField(number(v), code, "decimal"), true
	case "SECTION", "SECTIONPAGES":
		index, known := b.section, true
		if b.header != nil {
			index = b.header.section
			b.dynamic = true
		}
		if code.Type == "SECTION" {
			return formatField(index+1, code, "decimal"), known
		}
		v := b.fact(factKey{what: "sectionpages", n: index}, "1", func(m *pageMap) string {
			n := 0
			for _, p := range m.res.Pages {
				if p.Section == index {
					n++
				}
			}
			return strconv.Itoa(n)
		})
		return formatField(number(v), code, "decimal"), true
	}
	if !a.update {
		return "", false
	}
	switch code.Type {
	case "SEQ":
		n, known := a.seq[id]
		if !known {
			return "", false
		}
		if _, hidden := code.Switch("h"); hidden {
			if _, formatted := code.Switch("*"); !formatted {
				return "", true
			}
		}
		return formatField(n, code, "decimal"), true
	case "REF", "PAGEREF":
		if len(code.Arguments) == 0 {
			return "", false
		}
		mark := a.bookmarks[code.Arguments[0]]
		if mark == nil {
			b.note("layout.field-source-missing")
			return "", false
		}
		_, relative := code.Switch("p")
		above := a.order[mark.para] <= a.order[para.Node()]
		position := "below"
		if above {
			position = "above"
		}
		if code.Type == "REF" {
			if relative {
				return position, true
			}
			return caseSwitch(mark.text, code), true
		}
		key := factKey{what: "pageref", node: id}
		shown := b.shownRuns
		return b.fact(key, "1", func(m *pageMap) string {
			i, found := m.paras[mark.para]
			page := m.page(i, found)
			if page == nil {
				return "1"
			}
			text := page.Printed
			if _, ok := code.Switch("*"); ok {
				text = formatField(page.printed, code, "decimal")
			}
			if !relative {
				return text
			}
			own, placed := m.runs[shown[id]]
			if !placed {
				own, placed = m.paras[para.Node()]
			}
			if placed && own == i {
				return position
			}
			return "on page " + text
		}), true
	}
	return "", false
}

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
	shown := b.shownRuns
	return b.fact(factKey{what: "page", node: id}, "1", func(m *pageMap) string {
		i, found := m.runs[shown[id]]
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

// caseSwitch applies the formatting switches that change case.
func caseSwitch(s string, code document.FieldCode) string {
	for _, sw := range code.Switches {
		if sw.Name != "*" {
			continue
		}
		switch strings.ToLower(sw.Value) {
		case "upper":
			s = strings.ToUpper(s)
		case "lower":
			s = strings.ToLower(s)
		}
	}
	return s
}

// generated builds the paragraphs that stand for a table of contents or an
// index, or none where the document has nothing to list.
func (b *builder) generated(r *rebuild) ([]document.Paragraph, error) {
	var x strings.Builder
	switch r.code.Type {
	case "TOC":
		b.contents(&x, r)
	case "INDEX":
		b.index(&x, r)
	}
	if x.Len() == 0 {
		return nil, nil
	}
	return b.doc.DetachedParagraphs(x.String())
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

// index writes the entries of an index (ECMA-376 Part 1, 17.16.5.29): the XE
// fields in alphabetical order, subentries below their entries.
func (b *builder) index(x *strings.Builder, r *rebuild) {
	separator, ok := r.code.Switch("e")
	if !ok {
		separator = ", "
	}
	type item struct {
		term  []string
		key   []string
		paras []markup.Node
	}
	var items []*item
	seen := map[string]*item{}
	for _, e := range b.a.entries {
		// An entry's own levels come first, so that each stands above its
		// subentries.
		for n := 1; n <= len(e.term); n++ {
			id := strings.Join(e.term[:n], "\x00")
			it := seen[id]
			if it == nil {
				it = &item{term: e.term[:n]}
				for _, part := range e.term[:n] {
					it.key = append(it.key, strings.ToLower(part))
				}
				seen[id] = it
				items = append(items, it)
			}
			if n == len(e.term) {
				it.paras = append(it.paras, e.para)
			}
		}
	}
	slices.SortStableFunc(items, func(a, c *item) int { return slices.Compare(a.key, c.key) })
	for i, it := range items {
		text := it.term[len(it.term)-1]
		if len(it.paras) > 0 {
			paras := it.paras
			list := b.fact(factKey{what: "index", node: r.start, n: i}, "1", func(m *pageMap) string {
				var out []string
				last := -1
				for _, p := range paras {
					i, found := m.paras[p]
					if page := m.page(i, found); page != nil && i != last {
						out = append(out, page.Printed)
						last = i
					}
				}
				return strings.Join(out, ", ")
			})
			text += separator + list
		}
		b.entry(x, "index "+strconv.Itoa(len(it.term)), len(it.term), 0, text)
	}
}
