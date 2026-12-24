package document

import (
	"iter"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// HeaderType says which pages a header or footer is for.
type HeaderType uint8

// The header and footer types.
const (
	DefaultHeader HeaderType = iota
	FirstHeader              // the first page of a section with a title page
	EvenHeader               // even pages, when the document tells them apart
)

var headerTypeNames = [...]string{"default", "first", "even"}

// String returns "default", "first" or "even".
func (t HeaderType) String() string {
	if int(t) < len(headerTypeNames) {
		return headerTypeNames[t]
	}
	return "default"
}

// SectionType says where a section starts.
type SectionType uint8

// The section types.
const (
	NextPage SectionType = iota
	Continuous
	EvenPage
	OddPage
	NextColumn
)

var sectionTypeNames = [...]string{"nextPage", "continuous", "evenPage", "oddPage", "nextColumn"}

// String returns the w:type value of the section type.
func (t SectionType) String() string {
	if int(t) < len(sectionTypeNames) {
		return sectionTypeNames[t]
	}
	return "nextPage"
}

// PageMargins are the margins of a page.
type PageMargins struct {
	Top, Right, Bottom, Left Twips
	// Header and Footer are the distances of the header from the top edge and
	// of the footer from the bottom edge.
	Header, Footer, Gutter Twips
}

// Column is one column of a section with columns of unequal width.
type Column struct{ Width, Space Twips }

// PageSetup is what a section says about its pages. The defaults are those of a
// section that says nothing: US Letter, portrait, one inch margins.
type PageSetup struct {
	Width, Height Twips
	Landscape     bool
	Margins       PageMargins

	Type        SectionType
	TitlePage   bool
	RightToLeft bool
	// VerticalAlign is "top", "center", "both" or "bottom".
	VerticalAlign string
	TextDirection string

	// Columns is the number of text columns and ColumnSpace the space between
	// columns of equal width. Unequal columns are listed in Unequal.
	Columns         int
	ColumnSpace     Twips
	Unequal         []Column
	ColumnSeparator bool

	// PageNumberStart restarts page numbering; PageNumberFormat is a number
	// format such as "decimal" or "lowerRoman".
	PageNumberStart  Opt[int]
	PageNumberFormat string
	// ChapterStyle, when 1 to 9, puts the number of the last heading of that
	// level before the page number, separated as ChapterSeparator says:
	// "hyphen", "period", "colon", "emDash" or "enDash".
	ChapterStyle     int
	ChapterSeparator string

	// HasGrid reports a section with a document grid. GridType is "default",
	// "lines", "linesAndChars" or "snapToChars", LinePitch the distance
	// between grid lines, and CharSpace the extra room of each character in
	// 4096ths of a point.
	HasGrid   bool
	GridType  string
	LinePitch Twips
	CharSpace Opt[int]
	// LineNumbering is set for a section that says how its lines are numbered.
	LineNumbering Opt[LineNumbering]
	// Borders are those around the pages; no side is visible where the section
	// sets none.
	Borders    PageBorders
	NoEndnotes bool
}

// Section is a run of the body that shares a page setup. A list of sections is
// stale once a section break is added or removed.
type Section struct {
	d     *Document
	all   []*Section
	index int
	sect  markup.Node // zero for a body without w:sectPr
	body  markup.Node
}

// Index returns the position of the section, from zero.
func (s *Section) Index() int { return s.index }

// Node returns the w:sectPr element, the zero Node for a body that has none.
func (s *Section) Node() markup.Node { return s.sect }

// Sections returns the sections of the document, at least one.
func (d *Document) Sections() ([]*Section, error) {
	body, err := d.Body()
	if err != nil {
		return nil, err
	}
	var out []*Section
	for p := range body.blockNodes() {
		if sect := child(child(p, "pPr"), "sectPr"); !sect.IsZero() && isW(p, "p") {
			out = append(out, &Section{sect: sect})
		}
	}
	out = append(out, &Section{sect: body.node.Child(nsW, "sectPr")})
	for i, s := range out {
		s.d, s.index, s.body = d, i, body.node
	}
	for _, s := range out {
		s.all = out
	}
	return out, nil
}

// blockNodes iterates over the paragraph and table elements.
func (c container) blockNodes() iter.Seq[markup.Node] {
	return func(yield func(markup.Node) bool) {
		walk(c.node, func(n markup.Node) bool {
			return !isW(n, "p") && !isW(n, "tbl") || yield(n)
		})
	}
}

// Blocks iterates over the paragraphs and tables of the section.
func (s *Section) Blocks() iter.Seq[Block] {
	return func(yield func(Block) bool) {
		at := 0
		c := container{s.d, s.d.main, s.body}
		// A document of many sections is divided once, not once for each.
		if len(s.all) > manySections {
			for _, n := range s.divided()[s.index] {
				if !yield(c.block(n)) {
					return
				}
			}
			return
		}
		for n := range c.blockNodes() {
			if at == s.index && !yield(c.block(n)) {
				return
			}
			if isW(n, "p") && !child(child(n, "pPr"), "sectPr").IsZero() {
				at++
			}
			if at > s.index {
				return
			}
		}
	}
}

const manySections = 16

// divided returns the paragraphs and tables of every section.
func (s *Section) divided() [][]markup.Node {
	return s.d.current().blocks.get(struct{}{}, func() [][]markup.Node {
		out := make([][]markup.Node, len(s.all))
		at := 0
		for n := range (container{s.d, s.d.main, s.body}).blockNodes() {
			if at < len(out) {
				out[at] = append(out[at], n)
			}
			if isW(n, "p") && !child(child(n, "pPr"), "sectPr").IsZero() {
				at++
			}
		}
		return out
	})
}

// Setup returns the page setup of the section.
func (s *Section) Setup() PageSetup {
	p := PageSetup{Width: 12240, Height: 15840, Columns: 1, ColumnSpace: 720, VerticalAlign: "top", PageNumberFormat: "decimal", ChapterSeparator: "hyphen",
		TextDirection: "lrTb", GridType: "default",
		Margins: PageMargins{Top: 1440, Right: 1440, Bottom: 1440, Left: 1440, Header: 720, Footer: 720}}
	for c := range kids(s.sect) {
		switch wName(c) {
		case "type":
			for i, n := range sectionTypeNames {
				if n == val(c) {
					p.Type = SectionType(i)
				}
			}
		case "pgSz":
			w, h := twipsAttr(c, "w"), twipsAttr(c, "h")
			if w.Value > 0 && h.Value > 0 {
				p.Width, p.Height = w.Value, h.Value
			} else {
				s.d.once("docx.section-page-size-invalid", itoa(s.index), "a page size that cannot be used")
			}
			p.Landscape = attrS(c, "orient") == "landscape"
		case "pgMar":
			m := &p.Margins
			for _, x := range []struct {
				name string
				dst  *Twips
			}{{"top", &m.Top}, {"right", &m.Right}, {"bottom", &m.Bottom}, {"left", &m.Left}, {"header", &m.Header}, {"footer", &m.Footer}, {"gutter", &m.Gutter}} {
				*x.dst = twipsAttr(c, x.name).Or(*x.dst)
			}
		case "cols":
			if n, ok := intAttr(c, "num"); ok && n > 0 && n <= 45 {
				p.Columns = n
			}
			p.ColumnSpace = twipsAttr(c, "space").Or(720)
			v, ok := attr(c, "sep")
			p.ColumnSeparator = ok && onOff(v)
			if v, ok := attr(c, "equalWidth"); ok && !onOff(v) {
				cols := 0
				for col := range kids(c) {
					if !isW(col, "col") {
						continue
					}
					if cols++; len(p.Unequal) < 45 {
						p.Unequal = append(p.Unequal, Column{twipsAttr(col, "w").Value, twipsAttr(col, "space").Value})
					}
				}
				if n, ok := intAttr(c, "num"); ok && cols > 0 && n != cols {
					s.d.once("docx.section-columns-mismatch", itoa(s.index), "the number of columns is not the number described")
				}
				if len(p.Unequal) > 0 {
					p.Columns = len(p.Unequal)
				}
			}
		case "titlePg":
			p.TitlePage = toggle(c)
		case "bidi":
			p.RightToLeft = toggle(c)
		case "vAlign":
			p.VerticalAlign = val(c)
		case "textDirection":
			p.TextDirection = val(c)
		case "pgNumType":
			if n, ok := intAttr(c, "start"); ok {
				p.PageNumberStart = Set(n)
			}
			if f, ok := attr(c, "fmt"); ok {
				p.PageNumberFormat = f
			}
			if n, ok := intAttr(c, "chapStyle"); ok && n >= 1 && n <= 9 {
				p.ChapterStyle = n
			}
			if v, ok := attr(c, "chapSep"); ok {
				p.ChapterSeparator = v
			}
		case "docGrid":
			p.HasGrid = true
			if t, ok := attr(c, "type"); ok {
				p.GridType = t
			}
			p.LinePitch = twipsAttr(c, "linePitch").Value
			if v, ok := intAttr(c, "charSpace"); ok {
				p.CharSpace = Set(v)
			}
		case "lnNumType":
			p.LineNumbering = Set(parseLineNumbering(c))
		case "pgBorders":
			p.Borders = s.d.pageBorders(c)
		case "noEndnote":
			p.NoEndnotes = toggle(c)
		}
	}
	return p
}

// ensureSect returns the section properties, creating those of the body if the
// last section has none.
func (s *Section) ensureSect() (markup.Node, error) {
	if s.sect.IsZero() {
		n, err := s.body.AppendXML(writer(s.body).el("sectPr", ""))
		if err != nil {
			return n, err
		}
		s.sect = n
	}
	return s.sect, nil
}

func (s *Section) edit(change func(sect markup.Node) error) error {
	sect, err := s.ensureSect()
	if err != nil {
		return err
	}
	return change(sect)
}

func (s *Section) set(local string, a ...string) error {
	sect, err := s.ensureSect()
	if err != nil {
		return err
	}
	return setAttrs(sect, sectPrOrder, local, a)
}

// SetPageSize sets the size of the page; a page wider than it is high is
// landscape.
func (s *Section) SetPageSize(width, height Twips) error {
	if width <= 0 || height <= 0 {
		return invalid("docx.page-size", "a page has a positive size")
	}
	orient := "portrait"
	if width > height {
		orient = "landscape"
	}
	return s.set("pgSz", "w", itoa(int(width)), "h", itoa(int(height)), "orient", orient)
}

// SetMargins sets all the page margins.
func (s *Section) SetMargins(m PageMargins) error {
	return s.set("pgMar", "top", itoa(int(m.Top)), "right", itoa(int(m.Right)), "bottom", itoa(int(m.Bottom)),
		"left", itoa(int(m.Left)), "header", itoa(int(m.Header)), "footer", itoa(int(m.Footer)), "gutter", itoa(int(m.Gutter)))
}

// SetType sets where the section starts.
func (s *Section) SetType(t SectionType) error { return s.set("type", "val", t.String()) }

// SetColumns sets columns of equal width. A line between columns stays; see
// [Section.SetColumnSeparator].
func (s *Section) SetColumns(n int, space Twips) error {
	if n < 1 || n > 45 || space < 0 {
		return invalid("docx.columns", "a section has 1 to 45 columns")
	}
	sect, err := s.ensureSect()
	if err != nil {
		return err
	}
	a := []string{"num", itoa(n), "space", itoa(int(space))}
	if v, ok := attr(sect.Child(nsW, "cols"), "sep"); ok {
		a = append(a, "sep", v)
	}
	return replaceChild(sect, sectPrOrder, "cols", writer(sect).el("cols", "", a...))
}

// SetColumnSeparator draws or removes the line between the columns.
func (s *Section) SetColumnSeparator(on bool) error {
	if on {
		return s.set("cols", "sep", "1")
	}
	if n := s.sect.Child(nsW, "cols"); !n.IsZero() {
		n.RemoveAttr(nsW, "sep")
	}
	return nil
}

// SetChapterNumbering puts the number of the last heading of a level, 1 to 9,
// before the page numbers; 0 removes it. The separator is "hyphen" (also for
// ""), "period", "colon", "emDash" or "enDash". The headings need a numbered
// list for Word to have a number to show.
func (s *Section) SetChapterNumbering(level int, separator string) error {
	switch separator {
	case "":
		separator = "hyphen"
	case "hyphen", "period", "colon", "emDash", "enDash":
	default:
		return invalid("docx.page-number", "not a chapter separator")
	}
	if level < 0 || level > 9 {
		return invalid("docx.page-number", "headings have levels 1 to 9")
	}
	if level == 0 {
		if n := s.sect.Child(nsW, "pgNumType"); !n.IsZero() {
			n.RemoveAttr(nsW, "chapStyle")
			n.RemoveAttr(nsW, "chapSep")
		}
		return nil
	}
	return s.set("pgNumType", "chapStyle", itoa(level), "chapSep", separator)
}

// SetPageNumberStart restarts page numbering at n.
func (s *Section) SetPageNumberStart(n int) error {
	if n < 0 {
		return invalid("docx.page-number", "page numbers are not negative")
	}
	return s.set("pgNumType", "start", itoa(n))
}

// SetTitlePage gives the first page its own header and footer.
func (s *Section) SetTitlePage(on bool) error {
	sect, err := s.ensureSect()
	if err != nil {
		return err
	}
	fragment := ""
	if on {
		fragment = writer(sect).el("titlePg", "")
	}
	return replaceChild(sect, sectPrOrder, "titlePg", fragment)
}

func kindOf(footer bool) (string, StoryKind) {
	if footer {
		return "footer", FooterStory
	}
	return "header", HeaderStory
}

// own returns the header or footer the section itself refers to, or nil.
func (s *Section) own(footer bool, typ HeaderType) *Story {
	name, kind := kindOf(footer)
	var found *Story
	for c := range kids(s.sect) {
		t := attrS(c, "type")
		if t == "" {
			t = "default"
		}
		if !isW(c, name+"Reference") || t != typ.String() {
			continue
		}
		if found != nil {
			s.d.once("docx.header-reference-duplicate", itoa(s.index), "a section refers to two "+name+"s of one type")
			break
		}
		var p *opc.Part
		if rels, err := s.d.main.Relationships(); err == nil {
			id, _ := c.Attr(nsR, "id")
			if rel, ok := rels.ByID(id); ok {
				p = rels.Part(rel)
			}
		}
		if p == nil {
			s.d.once("docx.header-missing", itoa(s.index), "a reference to a "+name+" that is not there")
			continue
		}
		found = s.d.headerFooter(p, kind)
	}
	return found
}

func (s *Section) inherited(footer bool, typ HeaderType) (*Story, bool) {
	if len(s.all) <= manySections {
		for i := s.index; i >= 0; i-- {
			if st := s.all[i].own(footer, typ); st != nil {
				return st, true
			}
		}
		return nil, false
	}
	all := s.d.current().inherited.get(headerKey{footer, typ}, func() []*Story {
		out := make([]*Story, len(s.all))
		var last *Story
		for i, x := range s.all {
			if st := x.own(footer, typ); st != nil {
				last = st
			}
			out[i] = last
		}
		return out
	})
	return all[s.index], all[s.index] != nil
}

type headerKey struct {
	footer bool
	typ    HeaderType
}

// Header returns the header the section shows on pages of the type: its own, or
// that of the nearest section before it that has one.
func (s *Section) Header(t HeaderType) (*Story, bool) { return s.inherited(false, t) }

// Footer is [Section.Header] for footers.
func (s *Section) Footer(t HeaderType) (*Story, bool) { return s.inherited(true, t) }

// OwnHeader returns the header the section itself refers to; a section without
// one is linked to the previous section.
func (s *Section) OwnHeader(t HeaderType) (*Story, bool) {
	st := s.own(false, t)
	return st, st != nil
}

// OwnFooter is [Section.OwnHeader] for footers.
func (s *Section) OwnFooter(t HeaderType) (*Story, bool) {
	st := s.own(true, t)
	return st, st != nil
}

// PageType returns which header and footer a page of the section shows: first
// is whether it is the first page of the section, and number the page number
// printed on it.
func (s *Section) PageType(first bool, number int) HeaderType {
	switch {
	case first && s.Setup().TitlePage:
		return FirstHeader
	case number%2 == 0 && s.d.EvenAndOddHeaders():
		return EvenHeader
	}
	return DefaultHeader
}

// AddHeader returns the section's own header of the type, creating an empty one
// if it has none. A title page needs [Section.SetTitlePage], and even pages
// [Document.SetEvenAndOddHeaders], to show theirs.
func (s *Section) AddHeader(t HeaderType) (*Story, error) { return s.add(false, t) }

// AddFooter is [Section.AddHeader] for footers.
func (s *Section) AddFooter(t HeaderType) (*Story, error) { return s.add(true, t) }

func (s *Section) add(footer bool, typ HeaderType) (*Story, error) {
	if typ > EvenHeader {
		return nil, invalid("docx.header-type", "no such header type")
	}
	if st := s.own(footer, typ); st != nil {
		return st, nil
	}
	sect, err := s.ensureSect()
	if err != nil {
		return nil, err
	}
	name, kind := kindOf(footer)
	p, rel, err := s.d.addPart(name, "<w:p/>", true)
	if err != nil {
		return nil, err
	}
	t := writer(sect)
	// A reference that led nowhere is replaced.
	for c := range sect.Elements() {
		if isW(c, name+"Reference") && attrS(c, "type") == typ.String() {
			if err := c.Remove(); err != nil {
				return nil, err
			}
		}
	}
	ref := "<" + t.p + ":" + name + `Reference xmlns:r="` + nsR + `" ` + t.p + `:type="` + typ.String() + `" r:id="` + rel.ID + `"/>`
	if ns, ok := sect.LookupNamespace("r"); ok && markup.Canonical(ns) == nsR {
		ref = "<" + t.p + ":" + name + "Reference " + t.p + `:type="` + typ.String() + `" r:id="` + rel.ID + `"/>`
	}
	// References of both kinds come first, in any order.
	var after markup.Node
	for c := range sect.Elements() {
		if n := wName(c); n == "headerReference" || n == "footerReference" {
			after = c
		}
	}
	if after.IsZero() {
		_, err = sect.PrependXML(ref)
	} else {
		_, err = after.InsertXMLAfter(ref)
	}
	if err != nil {
		return nil, err
	}
	st := s.d.headerFooter(p, kind)
	return st, nil
}

// EndSection makes the paragraph, which must be in the body itself, the last of
// a section. Both sections that result have the page setup of the one that was
// split.
func (p Paragraph) EndSection() error {
	if !isW(p.node.Parent(), "body") {
		return invalid("docx.section", "only a paragraph of the body ends a section")
	}
	if !child(p.pPr(), "sectPr").IsZero() {
		return nil
	}
	sections, err := p.d.Sections()
	if err != nil {
		return err
	}
	var in *Section
	for _, s := range sections {
		for b := range s.Blocks() {
			if b.Node() == p.node {
				in = s
			}
		}
	}
	if in == nil {
		return invalid("docx.section", "the paragraph is not in the body")
	}
	t := writer(p.node)
	sect := t.el("sectPr", "")
	if !in.sect.IsZero() {
		sect = string(in.sect.XML())
	}
	return p.editProps(func(pPr markup.Node) error {
		_, err := insertOrdered(pPr, pPrOrder, "sectPr", sect)
		return err
	})
}
