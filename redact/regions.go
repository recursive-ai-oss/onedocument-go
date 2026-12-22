package redact

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/internal/scrub"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Region is a place whose whole content is removed: [Paragraphs], [Cells],
// [Shape] or [Slide]. A region that finds nothing, or does not fit the kind of
// file, is reported as a gap.
type Region interface{ region() }

// Paragraphs are the paragraphs First to Last of a Word document's body,
// counted from 0 over every paragraph in document order, those of tables and
// text boxes included. Their comments, notes and pictures go with them.
type Paragraphs struct{ First, Last int }

// Cells are the cells of a range such as "A1:C3", "B:B" or "2:4" on a sheet.
// Their notes, links and the pictures anchored on them go with them.
type Cells struct{ Sheet, Range string }

// Shape is a shape, picture, table, chart or group of a slide, counted from 1,
// found by its name or, when Name is empty, by its id.
type Shape struct {
	Slide int
	Name  string
	ID    int
}

// Slide is a whole slide, counted from 1, with its notes and comments.
type Slide struct{ Number int }

func (Paragraphs) region() {}
func (Cells) region()      {}
func (Shape) region()      {}
func (Slide) region()      {}

const (
	minCopy   = 4    // shorter text turns up by chance
	maxCopies = 2000 // texts searched for
)

// removed notes text that a region took out, to be looked for elsewhere.
func (j *job) removed(text string) {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) < minCopy || slices.Contains(j.copies, text) {
		return
	}
	if len(j.copies) >= maxCopies {
		j.gap(RegionCopy, "more removed texts than are searched for")
		return
	}
	j.copies = append(j.copies, text)
}

// paragraphText is the text of the runs below n.
func paragraphText(n markup.Node) string {
	var b strings.Builder
	for _, e := range scrub.Elements(n) {
		if l := e.LocalName(); l == "t" || l == "delText" {
			b.WriteString(e.Text())
		}
	}
	return b.String()
}

func (j *job) regions(d *scrub.Doc) {
	var slides []scrub.Slide
	if d.Kind == scrub.Show {
		slides = d.Slides() // numbers refer to the file as it was
	}
	var whole []scrub.Slide
	for i, r := range j.plan.Regions {
		at := "region " + strconv.Itoa(i+1)
		switch r := r.(type) {
		case Paragraphs:
			if d.Kind != scrub.Word {
				j.gap(RegionNotApplicable, at)
			} else if !j.paragraphs(d, r) {
				j.gap(RegionFailed, at)
			}
		case Cells:
			if d.Kind != scrub.Sheet {
				j.gap(RegionNotApplicable, at)
			} else if !j.cells(d, r) {
				j.gap(RegionFailed, at)
			}
		case Shape:
			if d.Kind != scrub.Show {
				j.gap(RegionNotApplicable, at)
			} else if r.Slide < 1 || r.Slide > len(slides) || !j.shape(d, slides[r.Slide-1], r) {
				j.gap(RegionFailed, at)
			}
		case Slide:
			if d.Kind != scrub.Show {
				j.gap(RegionNotApplicable, at)
			} else if r.Number < 1 || r.Number > len(slides) {
				j.gap(RegionFailed, at)
			} else {
				whole = append(whole, slides[r.Number-1])
			}
		default:
			j.gap(RegionNotApplicable, at)
		}
	}
	for _, s := range whole {
		for _, q := range append([]*opc.Part{s.Part}, d.Related(s.Part, "notesSlide")...) {
			for _, p := range scrub.Find(d.Root(q), scrub.NSA, "p") {
				j.removed(paragraphText(p))
			}
		}
		j.count("region-link", s.Part.Name(), d.RemoveSlide(s))
		j.count("region", s.Part.Name(), 1)
	}
}

func (j *job) paragraphs(d *scrub.Doc, r Paragraphs) bool {
	main := d.Pkg.MainPart()
	all := scrub.Find(d.Root(main).Child(scrub.NSW, "body"), scrub.NSW, "p")
	if r.First < 0 || r.Last < r.First || r.Last >= len(all) {
		return false
	}
	comments, footnotes, endnotes := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, p := range all[r.First : r.Last+1] {
		if !scrub.Attached(p) {
			continue
		}
		for _, e := range scrub.Elements(p) {
			switch e.LocalName() {
			case "commentReference", "commentRangeStart", "commentRangeEnd":
				comments[scrub.Val(e, "id")] = true
			case "footnoteReference":
				footnotes[scrub.Val(e, "id")] = true
			case "endnoteReference":
				endnotes[scrub.Val(e, "id")] = true
			}
		}
		text := paragraphText(p)
		j.removed(text)
		for c := p.FirstChild(); !c.IsZero(); {
			next := c.Next()
			if !c.Is(scrub.NSW, "pPr") {
				_ = c.Remove()
			}
			c = next
		}
		if n := utf8.RuneCountInString(text); n > 0 {
			r, t := scrub.Qualify(p, "r"), scrub.Qualify(p, "t")
			_, _ = p.AppendXML("<" + r + "><" + t + ` xml:space="preserve">` + markup.Escape(j.mark(n)) + "</" + t + "></" + r + ">")
		}
		j.count("region", main.Name(), 1)
	}
	// Comments go whole; a note keeps its place, emptied.
	for _, q := range d.Parts() {
		root := d.Root(q)
		if root.IsZero() || root.NamespaceURI() != scrub.NSW {
			continue
		}
		for _, e := range scrub.Elements(root) {
			if !scrub.Attached(e) || e.NamespaceURI() != scrub.NSW {
				continue
			}
			id := scrub.Val(e, "id")
			switch l := e.LocalName(); {
			case (l == "comment" || l == "commentRangeStart" || l == "commentRangeEnd" || l == "commentReference") && comments[id]:
				if l == "comment" {
					for _, p := range scrub.Find(e, scrub.NSW, "p") {
						j.removed(paragraphText(p))
					}
				}
				scrub.Cut(e)
			case l == "footnote" && footnotes[id], l == "endnote" && endnotes[id]:
				if scrub.Val(e, "type") != "" {
					continue
				}
				for _, p := range scrub.Find(e, scrub.NSW, "p") {
					j.removed(paragraphText(p))
				}
				for c := e.FirstChild(); !c.IsZero(); {
					next := c.Next()
					_ = c.Remove()
					c = next
				}
				_, _ = e.AppendXML("<" + scrub.Qualify(e, "p") + "/>")
			}
		}
	}
	return true
}

func (j *job) cells(d *scrub.Doc, r Cells) bool {
	rg, ok := scrub.ParseRange(r.Range)
	sheets := d.Sheets()
	i := slices.IndexFunc(sheets, func(s scrub.Tab) bool { return strings.EqualFold(s.Name, r.Sheet) })
	if !ok || i < 0 || sheets[i].Part == nil {
		return false
	}
	q, name := sheets[i].Part, sheets[i].Name
	location := name + "!" + r.Range
	cells := d.Cells(q)
	j.shared(d, cells, rg.Has, location)
	use, table := d.StringUse(), d.Strings()
	var strung []int
	formulas := false
	for _, c := range cells {
		if !rg.Has(c.Col, c.Row) {
			continue
		}
		if k, ok := scrub.StringIndex(c.Node); ok && k < len(table) {
			j.removed(scrub.ShownText(table[k]))
			strung = append(strung, k)
			use[k]--
		} else {
			j.removed(c.Node.Child(scrub.NSS, "v").Text())
			j.removed(paragraphText(c.Node.Child(scrub.NSS, "is")))
		}
		if f := c.Node.Child(scrub.NSS, "f"); !f.IsZero() {
			formulas = true
			if t := scrub.Val(f, "t"); t == "array" || t == "dataTable" {
				if ref, ok := scrub.ParseRange(scrub.Val(f, "ref")); ok && !(rg.Has(ref.Col1, ref.Row1) && rg.Has(ref.Col2, ref.Row2)) {
					j.gap(SharedFormulaExtent, location)
				}
			}
		}
		scrub.ClearCell(c.Node)
		j.count("region", q.Name(), 1)
	}
	for _, k := range strung {
		if use[k] == 0 {
			scrub.EmptyString(table[k])
		}
	}
	if formulas {
		d.DropCalcChain()
	}
	j.attached(d, q, rg)
	for _, p := range d.Parts() {
		root := d.Root(p)
		switch {
		case root.Is(scrub.NSS, "pivotCacheDefinition"):
			src := root.Child(scrub.NSS, "cacheSource").Child(scrub.NSS, "worksheetSource")
			if ref, ok := scrub.ParseRange(scrub.Val(src, "ref")); ok && strings.EqualFold(scrub.Val(src, "sheet"), name) && ref.Overlaps(rg) {
				j.gap(PivotCacheSource, p.Name())
			}
		case !root.IsZero() && root.LocalName() == "chartSpace":
			j.chart(d, p, name, rg)
		}
	}
	return true
}

// shared gives the cells outside the range their own formulas when the one
// they share is about to be removed (ECMA-376 Part 1, 18.3.1.40).
func (j *job) shared(d *scrub.Doc, cells []scrub.Cell, gone func(col, row int) bool, location string) {
	type master struct {
		formula  *calc.Formula
		col, row int
	}
	masters := map[string]master{}
	for _, c := range cells {
		f := c.Node.Child(scrub.NSS, "f")
		if scrub.Val(f, "t") != "shared" || scrub.Val(f, "ref") == "" || !gone(c.Col, c.Row) {
			continue
		}
		parsed, err := calc.Parse(f.Text())
		if err != nil {
			j.gap(SharedFormulaExtent, location)
			parsed = nil
		}
		masters[scrub.Val(f, "si")] = master{parsed, c.Col, c.Row}
	}
	for _, c := range cells {
		f := c.Node.Child(scrub.NSS, "f")
		m, ok := masters[scrub.Val(f, "si")]
		if !ok || gone(c.Col, c.Row) || scrub.Val(f, "t") != "shared" {
			continue
		}
		if m.formula == nil {
			_ = f.Remove()
			continue
		}
		_ = f.SetText(m.formula.Shift(c.Row-m.row, c.Col-m.col).Format(calc.Stored()))
		f.RemoveAttr("", "t")
		f.RemoveAttr("", "si")
	}
}

// attached removes the notes, threaded comments, links and drawings of the
// cells of a range.
func (j *job) attached(d *scrub.Doc, q *opc.Part, rg scrub.Range) {
	in := func(ref string) bool {
		r, ok := scrub.ParseRange(ref)
		return ok && r.Overlaps(rg)
	}
	for _, h := range scrub.Find(d.Root(q), scrub.NSS, "hyperlink") {
		if in(scrub.Val(h, "ref")) {
			j.removed(scrub.Val(h, "tooltip"))
			scrub.Cut(h)
		}
	}
	for _, kind := range []string{"comments", "threadedComment"} {
		for _, p := range d.Related(q, kind) {
			for _, e := range scrub.Elements(d.Root(p)) {
				if l := e.LocalName(); (l == "comment" || l == "threadedComment") && in(scrub.Val(e, "ref")) {
					for _, t := range scrub.Elements(e) {
						if t.LocalName() == "text" {
							j.removed(t.Text())
						}
					}
					scrub.Cut(e)
				}
			}
		}
	}
	d.DropNoteShapes(q, rg.Has)
	for _, p := range d.Related(q, "drawing") {
		for anchor := range d.Root(p).Elements() {
			from := anchor
			if anchor.NamespaceURI() == scrub.NSMC {
				continue
			}
			from = anchor.Child(anchor.NamespaceURI(), "from")
			if from.IsZero() {
				continue
			}
			col, err1 := strconv.Atoi(strings.TrimSpace(from.Child(anchor.NamespaceURI(), "col").Text()))
			row, err2 := strconv.Atoi(strings.TrimSpace(from.Child(anchor.NamespaceURI(), "row").Text()))
			if err1 == nil && err2 == nil && rg.Has(col+1, row+1) {
				scrub.Cut(anchor)
			}
		}
	}
}

// chart drops the copies a chart keeps of the cells of a range: its caches and
// its embedded workbook.
func (j *job) chart(d *scrub.Doc, q *opc.Part, sheet string, rg scrub.Range) {
	hit := false
	for _, e := range scrub.Elements(d.Root(q)) {
		if e.LocalName() != "f" {
			continue
		}
		name, ref, ok := strings.Cut(e.Text(), "!")
		if !ok || !strings.EqualFold(strings.Trim(name, "'"), sheet) {
			continue
		}
		if r, ok := scrub.ParseRange(ref); !ok || !r.Overlaps(rg) {
			continue
		}
		hit = true
		for c := range e.Parent().Elements() {
			if strings.HasSuffix(c.LocalName(), "Cache") {
				_ = c.Remove()
			}
		}
	}
	if hit {
		for _, x := range scrub.Find(d.Root(q), d.Root(q).NamespaceURI(), "externalData") {
			id, _ := x.Attr(scrub.NSR, "id")
			d.DropRel(q, id)
		}
	}
}

func (j *job) shape(d *scrub.Doc, s scrub.Slide, r Shape) bool {
	root := d.Root(s.Part)
	for _, e := range scrub.Elements(root) {
		if e.LocalName() != "cNvPr" {
			continue
		}
		if r.Name != "" && scrub.Val(e, "name") != r.Name || r.Name == "" && scrub.Val(e, "id") != strconv.Itoa(r.ID) {
			continue
		}
		shape := e.Parent().Parent() // cNvPr is in the shape's non-visual properties
		if !shape.Parent().Is(scrub.NSP, "spTree") && shape.LocalName() == "spTree" {
			continue // the slide's own group
		}
		ids := map[string]bool{}
		for _, c := range scrub.Elements(shape) {
			if c.LocalName() == "cNvPr" {
				ids[scrub.Val(c, "id")] = true
			}
		}
		for _, p := range scrub.Find(shape, scrub.NSA, "p") {
			j.removed(paragraphText(p))
		}
		if timing := root.Child(scrub.NSP, "timing"); !timing.IsZero() && slices.ContainsFunc(scrub.Elements(timing), func(n markup.Node) bool {
			v, ok := n.Attr("", "spid")
			return ok && ids[v]
		}) {
			_ = timing.Remove()
			j.gap(AnimationsRemoved, s.Part.Name())
		}
		scrub.Cut(shape)
		j.count("region", s.Part.Name(), 1)
		return true
	}
	return false
}

// results removes the formulas whose last result holds a match: kept, they
// could compute the text again.
func (j *job) results(d *scrub.Doc, q *opc.Part) {
	if !d.Root(q).Is(scrub.NSS, "worksheet") {
		return
	}
	cells := d.Cells(q)
	hit := map[[2]int]bool{}
	for _, c := range cells {
		if !c.Node.Child(scrub.NSS, "f").IsZero() && scrub.Val(c.Node, "t") != "s" &&
			(len(j.matches(c.Node.Child(scrub.NSS, "v").Text())) > 0 || j.shown[q][[2]int{c.Col, c.Row}] != "") {
			hit[[2]int{c.Col, c.Row}] = true
		}
	}
	if len(hit) == 0 {
		return
	}
	gone := func(col, row int) bool { return hit[[2]int{col, row}] }
	j.shared(d, cells, gone, q.Name())
	for _, c := range cells {
		if gone(c.Col, c.Row) {
			_ = c.Node.Child(scrub.NSS, "f").Remove()
		}
	}
	d.DropCalcChain()
}
