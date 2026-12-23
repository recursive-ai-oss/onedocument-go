package template

import (
	"bytes"
	"io"
	"net/url"
	"slices"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/presentation"
)

const (
	codeDeckScope     = "pptx.template-scope-unsupported"
	codeDeckPosition  = "pptx.template-image-position"
	codeDeckImage     = "pptx.template-image-invalid"
	codeDeckOrphan    = "pptx.template-orphan-unit"
	codeDeckInjection = "pptx.template-injection-unsupported"
)

// deckBinder binds presentations.
//
// The whole deck is one story, so that a block can span slides: the root holds
// a node for each slide, which holds its shape tree and that of its notes. A
// node with tags below it has a unit for each paragraph; anything else is a
// leaf that is copied as it is.
type deckBinder struct {
	t      *Template
	data   []byte
	root   *node
	slides []*node
	// The charts that hold tags, by slide and by the slide's relationship to
	// each, which a copy of the slide keeps.
	charts []slideChart
}

type slideChart struct {
	slide int
	rel   string
	fill  *officeChart
}

type deckKind uint8

const (
	deckSlide deckKind = iota
	deckTree           // the shape tree of a slide or of its notes
	deckNotesTree
	deckShape
	deckGroup
	deckTable
	deckRow
	deckCell
	deckParagraph
)

type deckRef struct {
	kind deckKind
	// el is the element the node stands for. holder is el or a descendant of it
	// whose children the kids of the node stand for; zero in a leaf.
	el, holder markup.Node
	index      int  // of a slide
	top        bool // a shape that is not in a group
}

// deckLink is a hyperlink of a run whose target holds a tag. Its segment has
// no text: the target is rendered where it stands.
type deckLink struct {
	run     markup.Node
	id, typ string
}

func newDeckBinder(t *Template, data []byte) (*deckBinder, error) {
	p, err := presentation.OpenBytes(data, presentation.WithLimits(t.cfg.lim.File))
	if err != nil {
		return nil, err
	}
	b := &deckBinder{t: t, data: data, root: &node{}}
	tagged := false
	for s := range p.Slides() {
		if err := s.Load(); err != nil {
			return nil, err
		}
		root := s.Node()
		n := &node{ref: &deckRef{kind: deckSlide, index: len(b.slides)}, size: len(root.XML())}
		if err := b.bindCharts(s, len(b.slides)); err != nil {
			return nil, err
		}
		loc := diag.Location{Part: s.Part().Name()}
		var kids []*node
		has := false
		tree, ok := b.tree(deckTree, root, loc, s)
		kids, has = append(kids, tree), ok
		if notes := s.Notes(); notes != nil {
			tree, ok := b.tree(deckNotesTree, notes.Node(), diag.Location{Part: notes.Part().Name()}, notes)
			kids, has = append(kids, tree), has || ok
		}
		if has {
			n.add(kids...)
			tagged = true
		}
		b.slides = append(b.slides, n)
		b.root.add(n)
	}
	if !tagged {
		b.root = nil
	}
	return b, nil
}

// bindCharts finds the charts of a slide whose data holds tags. A chart that
// two slides share is filled once.
func (b *deckBinder) bindCharts(s *presentation.Slide, index int) error {
	rels, err := s.Part().Relationships()
	if err != nil {
		return err
	}
	for rel := range rels.ByType(relDoc + "chart") {
		p := rels.Part(rel)
		if p == nil || slices.ContainsFunc(b.charts, func(c slideChart) bool { return c.fill.chart == p.Name() }) {
			continue
		}
		c, err := b.t.newChart(p)
		if err != nil {
			return err
		}
		if c != nil {
			b.charts = append(b.charts, slideChart{index, rel.ID, c})
		}
	}
	return nil
}

// fillCharts fills the charts of the slides that are shown, copies included.
// copies holds, for each slide of the template, the slides made of it.
func (b *deckBinder) fillCharts(r *run, p *presentation.Presentation, copies [][]*presentation.Slide) error {
	// Slides made of one may share a chart, which is filled once.
	done := map[string]bool{}
	for _, c := range b.charts {
		for _, s := range copies[c.slide] {
			rels, err := s.Part().Relationships()
			if err != nil {
				return err
			}
			rel, _ := rels.ByID(c.rel)
			chart := rels.Part(rel)
			if chart == nil || done[chart.Name()] {
				continue
			}
			done[chart.Name()] = true
			if err := c.fill.renderCopy(r, p.Package(), chart); err != nil || r.stopped() {
				return err
			}
		}
	}
	return nil
}

// tree builds the node of a shape tree and reports whether it holds a tag.
func (b *deckBinder) tree(kind deckKind, root markup.Node, loc diag.Location, on presentation.Surface) (*node, bool) {
	tree := childElement(childElement(root, "cSld"), "spTree")
	ref := &deckRef{kind: kind, el: tree}
	n := &node{ref: ref}
	kids, has := b.shapes(tree, loc, on, true)
	if has {
		ref.holder = tree
		n.add(kids...)
	}
	return n, has
}

func isShapeElement(n markup.Node) bool {
	switch n.LocalName() {
	case "sp", "grpSp", "graphicFrame", "pic", "cxnSp", "contentPart", "AlternateContent":
		return true
	}
	return false
}

func (b *deckBinder) shapes(tree markup.Node, loc diag.Location, on presentation.Surface, top bool) (kids []*node, has bool) {
	if tree.IsZero() {
		return nil, false
	}
	for el := range tree.Elements() {
		if !isShapeElement(el) {
			continue
		}
		shape := el
		if el.LocalName() == "AlternateContent" {
			// The branch that applies is the first choice.
			shape = markup.Node{}
			for c := range childElement(el, "Choice").Elements() {
				if isShapeElement(c) {
					shape = c
					break
				}
			}
		}
		ref := &deckRef{kind: deckShape, el: el, top: top}
		n := &node{ref: ref}
		switch shape.LocalName() {
		case "sp":
			body := childElement(shape, "txBody")
			if units, ok := b.paragraphs(body, loc, on); ok {
				ref.holder = body
				n.add(units...)
				has = true
			}
		case "grpSp":
			if inner, ok := b.shapes(shape, loc, on, false); ok {
				ref.kind, ref.holder = deckGroup, shape
				n.add(inner...)
				has = true
			}
		case "graphicFrame":
			tbl := childElement(childElement(childElement(shape, "graphic"), "graphicData"), "tbl")
			if rows, ok := b.rows(tbl, loc, on); ok {
				ref.kind, ref.holder, n.role = deckTable, tbl, roleTable
				n.add(rows...)
				has = true
			}
		}
		if ref.holder.IsZero() {
			n.size = len(el.XML())
		}
		kids = append(kids, n)
	}
	return kids, has
}

func (b *deckBinder) rows(tbl markup.Node, loc diag.Location, on presentation.Surface) (rows []*node, has bool) {
	if tbl.IsZero() {
		return nil, false
	}
	for tr := range tbl.Elements() {
		if tr.LocalName() != "tr" {
			continue
		}
		row := &node{ref: &deckRef{kind: deckRow, el: tr, holder: tr}, role: roleRow, size: 64}
		for tc := range tr.Elements() {
			if tc.LocalName() != "tc" {
				continue
			}
			ref := &deckRef{kind: deckCell, el: tc}
			cell := &node{ref: ref, role: roleCell, size: 64}
			body := childElement(tc, "txBody")
			if units, ok := b.paragraphs(body, loc, on); ok {
				ref.holder = body
				cell.add(units...)
				has = true
			} else {
				cell.size = len(tc.XML())
			}
			row.add(cell)
		}
		rows = append(rows, row)
	}
	return rows, has
}

// paragraphs makes the units of a text body and reports whether one holds a
// tag.
func (b *deckBinder) paragraphs(body markup.Node, loc diag.Location, on presentation.Surface) (units []*node, has bool) {
	if body.IsZero() {
		return nil, false
	}
	for p := range body.Elements() {
		if p.LocalName() != "p" {
			continue
		}
		u := &node{unit: true, loc: loc, ref: &deckRef{kind: deckParagraph, el: p}, size: 64}
		text := ""
		for c := range p.Elements() {
			switch c.LocalName() {
			case "pPr", "endParaRPr":
				u.size += len(c.XML())
				continue
			}
			s := segment{ref: c}
			switch c.LocalName() {
			case "r", "fld":
				s.text = childElement(c, "t").Text()
			case "br":
				s.text = "\v"
			default:
				s.object, s.keeps, s.size = true, true, len(c.XML())
			}
			text += s.text
			u.size += len(c.XML())
			u.segments = append(u.segments, s)
			if link, story := b.link(c, loc, on); story != nil {
				u.segments = append(u.segments, segment{object: true, ref: link, subs: []*node{story}})
				has = true
			}
		}
		has = has || b.t.hasTag(text)
		units = append(units, u)
	}
	return units, has
}

// link returns the story of the target of a run's hyperlink, when it is
// outside the presentation and holds a tag.
func (b *deckBinder) link(run markup.Node, loc diag.Location, on presentation.Surface) (*deckLink, *node) {
	h := childElement(childElement(run, "rPr"), "hlinkClick")
	if h.IsZero() {
		return nil, nil
	}
	rels, err := on.Part().Relationships()
	if err != nil {
		return nil, nil
	}
	for a := range h.Attrs() {
		if a.Name.Local != "id" {
			continue
		}
		if rel, ok := rels.ByID(a.Value); ok && rel.External {
			target := rel.Target
			if decoded, err := url.PathUnescape(target); err == nil {
				target = decoded
			}
			if b.t.hasTag(target) {
				story := &node{}
				story.add(textUnit(target, loc, nil))
				return &deckLink{run, a.Value, rel.Type}, story
			}
		}
	}
	return nil, nil
}

func (b *deckBinder) stories() []*node {
	if b.root == nil {
		return nil
	}
	return []*node{b.root}
}

// place says where a unit stands: its slide, its shape tree and the shape of
// that tree, and the table it is in, if any.
func (b *deckBinder) place(n *node) (slide, tree, shape, table *node) {
	for ; n.parent != nil; n = n.parent {
		if r, ok := n.ref.(*deckRef); ok {
			switch r.kind {
			case deckSlide:
				slide = n
			case deckTree, deckNotesTree:
				tree = n
			case deckTable:
				table = n
			}
			if p, ok := n.parent.ref.(*deckRef); ok && (p.kind == deckTree || p.kind == deckNotesTree) {
				shape = n
			}
		}
	}
	return slide, tree, shape, table
}

func kidsSpan(parent, a, b *node) span {
	return span{parent: parent, first: childOf(parent, a).index, last: childOf(parent, b).index, whole: true}
}

func (b *deckBinder) span(hint string, first, last *node) (span, bool) {
	s1, tree1, shape1, table1 := b.place(first)
	s2, tree2, shape2, table2 := b.place(last)
	if s1 == nil || s2 == nil {
		// The target of a link: a story of one unit.
		return span{inline: true}, first == last
	}
	switch hint {
	case "inline", "cell":
		return span{inline: true}, first == last
	case "slide":
		return kidsSpan(b.root, s1, s2), true
	case "table-row":
		if table1 == nil || table1 != table2 {
			return span{}, false
		}
		return kidsSpan(table1, first, last), true
	case "table", "shape":
		if tree1 != tree2 || hint == "table" && (table1 == nil || table2 == nil) {
			return span{}, false
		}
		return kidsSpan(tree1, shape1, shape2), true
	case "paragraph", "list-item":
		if first.parent != last.parent {
			return span{}, false
		}
		return kidsSpan(first.parent, first, last), true
	case "":
		if first == last {
			return span{inline: true}, true
		}
	default:
		return span{}, false
	}
	if first.parent == last.parent {
		return span{parent: first.parent, first: first.index, last: last.index}, true
	}
	common := commonParent(first, last)
	if common == b.root {
		return kidsSpan(b.root, s1, s2), true
	}
	switch common.ref.(*deckRef).kind {
	case deckSlide:
		// A slide and its notes.
		return kidsSpan(b.root, s1, s2), true
	case deckRow:
		return kidsSpan(common.parent, common, common), true
	}
	return kidsSpan(common, first, last), true
}

func (b *deckBinder) refuse(hint string, first, last *node) (string, string, bool) {
	if hint == "inline" || hint == "cell" {
		return codeDeckOrphan, "the tags are in different paragraphs: the text of the later ones is left out", true
	}
	return codeDeckScope, "the scope " + hint + " is not possible here: the structure decides what repeats", false
}

func (b *deckBinder) render(r *run, w io.Writer) error {
	p, err := presentation.OpenBytes(b.data, presentation.WithLimits(r.t.cfg.lim.File))
	if err != nil {
		return err
	}
	if b.root != nil {
		if err := b.fill(r, p); err != nil || r.stopped() {
			return err
		}
	} else if len(b.charts) > 0 {
		// Only the charts hold tags: every slide is shown once.
		var as [][]*presentation.Slide
		for s := range p.Slides() {
			as = append(as, []*presentation.Slide{s})
		}
		if err := b.fillCharts(r, p, as); err != nil || r.stopped() {
			return err
		}
	}
	if f := r.t.cfg.output; f != format.Unknown {
		if err := p.SetFormat(f); err != nil {
			return err
		}
	}
	var buf bytes.Buffer
	if _, err := p.WriteTo(&buf); err != nil {
		return err
	}
	_, err = w.Write(buf.Bytes())
	return err
}

func (b *deckBinder) fill(r *run, p *presentation.Presentation) error {
	outs := r.renderRange(b.root, b.root.lo, b.root.hi, nil)
	if r.stopped() {
		return nil
	}
	if limit := r.t.cfg.lim.File.WithDefaults().MaxParts; len(outs) > limit {
		return limitError("MaxParts", int64(limit))
	}
	slides := slices.Collect(p.Slides())
	if len(slides) != len(b.slides) {
		return diag.NewError(diag.ErrFormat, "pptx.slides-changed", diag.Location{}, "the slides cannot be read again")
	}
	count := make([]int, len(slides))
	for _, o := range outs {
		count[o.src.ref.(*deckRef).index]++
	}
	// The copies are made before any slide is changed.
	copies := make([][]*presentation.Slide, len(slides))
	for i, s := range slides {
		if count[i] > 0 {
			copies[i] = []*presentation.Slide{s}
		}
		for range count[i] - 1 {
			if r.stopped() {
				return nil
			}
			n, err := p.CopySlide(s)
			if err != nil {
				return err
			}
			copies[i] = append(copies[i], n)
		}
	}
	made := slices.Clone(copies)
	result := make([]*presentation.Slide, len(outs))
	for i, o := range outs {
		at := o.src.ref.(*deckRef).index
		result[i], copies[at] = copies[at][0], copies[at][1:]
		if err := b.slide(r, result[i], o); err != nil {
			return err
		}
		if r.stopped() {
			return nil
		}
	}
	if err := b.fillCharts(r, p, made); err != nil || r.stopped() {
		return err
	}
	for i, s := range slides {
		if count[i] == 0 {
			if err := p.RemoveSlide(s); err != nil {
				return err
			}
		}
	}
	for i, s := range result {
		if s.Index() != i {
			if err := p.MoveSlide(s, i); err != nil {
				return err
			}
		}
	}
	return nil
}
