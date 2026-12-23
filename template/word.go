package template

import (
	"cmp"
	"io"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// The namespaces of word-processing documents, in their Transitional form.
const (
	nsW    = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsR    = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	nsWP   = "http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"
	nsA    = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsPic  = "http://schemas.openxmlformats.org/drawingml/2006/picture"
	nsM    = "http://schemas.openxmlformats.org/officeDocument/2006/math"
	nsMC   = "http://schemas.openxmlformats.org/markup-compatibility/2006"
	nsW14  = "http://schemas.microsoft.com/office/word/2010/wordml"
	relDoc = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
)

type wordKind uint8

const (
	bodyPart wordKind = iota
	headerPart
	footerPart
	footnotesPart
	endnotesPart
	commentsPart
)

// The stories that hold notes, by the element that refers to them.
var noteKinds = map[string]wordKind{
	"footnoteReference": footnotesPart,
	"endnoteReference":  endnotesPart,
	"commentReference":  commentsPart,
}

// wordBinder binds a word-processing document. It is read-only once built.
type wordBinder struct {
	charts []*wordChart
	t      *Template
	data   []byte
	parts  []*wordPart // the body first, then headers, footers and notes
	notes  map[noteKey]*wordNote
	boxes  map[markup.Node]*node // the trees of text boxes
	ids    idSeeds
}

type noteKey struct {
	kind wordKind
	id   string
}

type wordPart struct {
	name string
	kind wordKind
	doc  *markup.Document
	root *node // of a body, header or footer
	// The notes of a footnotes, endnotes or comments part.
	notes []*wordNote
}

type wordNote struct {
	key        noteKey
	el         markup.Node
	tree       *node
	referenced bool
}

// wordRef is the binder's data of a node: its element, and for a content
// control the element that holds its content.
type wordRef struct {
	el, content markup.Node
	part        *wordPart
}

// wordSeg is the binder's data of a segment: the elements between the
// paragraph and it, and the element itself.
type wordSeg struct {
	chain []markup.Node
	el    markup.Node
	// boxes are the text boxes inside an object, in the order of subs.
	boxes []markup.Node
	note  noteKey // set for a reference to a note
}

func newWordBinder(t *Template, data []byte) (*wordBinder, error) {
	d, err := document.OpenBytes(data, document.WithLimits(t.cfg.lim.File))
	if err != nil {
		return nil, err
	}
	b := &wordBinder{t: t, data: data, notes: map[noteKey]*wordNote{}, boxes: map[markup.Node]*node{}}
	pkg := d.Package()
	main := pkg.MainPart()
	rels, err := main.Relationships()
	if err != nil {
		return nil, err
	}
	seen := map[*opc.Part]bool{}
	add := func(p *opc.Part, kind wordKind) error {
		if p == nil || seen[p] {
			return nil
		}
		seen[p] = true
		data, err := p.Data()
		if err != nil {
			return err
		}
		doc, err := markup.Parse(data, markup.WithLimits(t.cfg.lim.File), markup.WithPart(p.Name()))
		if err != nil {
			return err
		}
		b.parts = append(b.parts, &wordPart{name: p.Name(), kind: kind, doc: doc})
		b.ids.scan(doc.Root())
		return nil
	}
	if err := add(main, bodyPart); err != nil {
		return nil, err
	}
	for _, k := range []struct {
		rel  string
		kind wordKind
	}{{"header", headerPart}, {"footer", footerPart}, {"footnotes", footnotesPart}, {"endnotes", endnotesPart}, {"comments", commentsPart}} {
		for rel := range rels.ByType(relDoc + k.rel) {
			if err := add(rels.Part(rel), k.kind); err != nil {
				return nil, err
			}
		}
	}
	for _, p := range b.parts {
		if err := b.bindCharts(pkg.Part(p.name), seen); err != nil {
			return nil, err
		}
	}
	// Notes are built first, so that references can take their trees.
	for _, p := range b.parts {
		if p.kind < footnotesPart {
			continue
		}
		for el := range p.doc.Root().Elements() {
			id, ok := el.Attr(nsW, "id")
			if typ, has := el.Attr(nsW, "type"); !ok || has && typ != "normal" {
				continue
			}
			n := &wordNote{key: noteKey{p.kind, id}, el: el}
			n.tree = b.container(p, el, el, true)
			p.notes = append(p.notes, n)
			b.notes[n.key] = n
		}
	}
	for _, p := range b.parts {
		root := p.doc.Root()
		switch p.kind {
		case bodyPart:
			body := root.Child(nsW, "body")
			if body.IsZero() {
				return nil, diag.NewError(diag.ErrFormat, "docx.no-body", diag.Location{Part: p.name}, "the document has no body")
			}
			p.root = b.container(p, body, body, false)
		case headerPart, footerPart:
			p.root = b.container(p, root, root, false)
		}
	}
	return b, nil
}

// bindCharts finds the charts of a story whose data holds tags.
func (b *wordBinder) bindCharts(story *opc.Part, seen map[*opc.Part]bool) error {
	rels, err := story.Relationships()
	if err != nil {
		return err
	}
	for rel := range rels.ByType(relDoc + "chart") {
		p := rels.Part(rel)
		if p == nil || seen[p] {
			continue
		}
		seen[p] = true
		c, err := b.t.newWordChart(p)
		if err != nil {
			return err
		}
		if c != nil {
			b.charts = append(b.charts, c)
		}
	}
	return nil
}

func isW(n markup.Node, local string) bool { return n.Is(nsW, local) }

// isProperties reports whether an element of a container is about the
// container rather than part of its content.
func isProperties(n markup.Node) bool {
	if n.Name().Space != nsW {
		return false
	}
	switch n.LocalName() {
	case "tblPr", "tblGrid", "tblPrEx", "trPr", "tcPr", "sdtPr", "sdtEndPr", "customXmlPr", "sectPr":
		return true
	}
	return false
}

// container builds the node of an element whose content element is content.
// inNote says the story is itself a note, whose references are not followed.
func (b *wordBinder) container(p *wordPart, el, content markup.Node, inNote bool) *node {
	n := &node{ref: &wordRef{el, content, p}, loc: diag.Location{Part: p.name}}
	for c := range content.Elements() {
		if isProperties(c) {
			continue
		}
		var k *node
		switch name := c.Name(); {
		case name.Space == nsW && name.Local == "p":
			k = b.paragraph(p, c, inNote)
		case name.Space == nsW && (name.Local == "tbl" || name.Local == "tr" || name.Local == "tc" ||
			name.Local == "customXml" || name.Local == "ins" || name.Local == "moveTo"):
			k = b.container(p, c, c, inNote)
			switch name.Local {
			case "tbl":
				k.role = roleTable
			case "tr":
				k.role = roleRow
			case "tc":
				k.role = roleCell
			}
		case name.Space == nsW && name.Local == "sdt" && !c.Child(nsW, "sdtContent").IsZero():
			k = b.container(p, c, c.Child(nsW, "sdtContent"), inNote)
		default:
			// Anything else is carried along with its neighbours.
			k = &node{unit: true, ref: &wordRef{c, c, p}, loc: n.loc, size: len(c.XML()),
				segments: []segment{{object: true, ref: &wordSeg{el: c}}}}
		}
		n.add(k)
	}
	n.size = 2*len(el.QName()) + 16
	for c := range content.Elements() {
		if isProperties(c) && !isW(c, "sectPr") {
			n.size += len(c.XML())
		}
	}
	return n
}

func (b *wordBinder) paragraph(p *wordPart, el markup.Node, inNote bool) *node {
	n := &node{unit: true, ref: &wordRef{el, el, p}, loc: diag.Location{Part: p.name}, size: len(el.XML())}
	if pPr := el.Child(nsW, "pPr"); !pPr.IsZero() && !pPr.Child(nsW, "sectPr").IsZero() {
		n.keep = true // dropping it would drop a section break
	}
	b.inline(n, el, nil, inNote)
	return n
}

// inline adds the segments of the content of el, which chain leads to.
func (b *wordBinder) inline(n *node, el markup.Node, chain []markup.Node, inNote bool) {
	object := func(c markup.Node, chain []markup.Node, keeps bool) (*wordSeg, int) {
		s := &wordSeg{chain: chain, el: c}
		n.segments = append(n.segments, segment{object: true, keeps: keeps, ref: s})
		return s, len(n.segments) - 1
	}
	for c := range el.Elements() {
		name := c.Name()
		if name.Space == nsW {
			switch name.Local {
			case "pPr", "rPr", "smartTagPr", "customXmlPr", "sdtPr", "sdtEndPr":
				continue
			case "r":
				inner := append(slices.Clip(chain), c)
				empty := true
				for rc := range c.Elements() {
					if isW(rc, "rPr") {
						continue
					}
					empty = false
					if isW(rc, "t") {
						n.segments = append(n.segments, segment{text: rc.Text(), ref: &wordSeg{chain: inner, el: rc}})
						continue
					}
					b.object(n, rc, inner, inNote)
				}
				if empty {
					object(c, chain, false)
				}
				continue
			case "hyperlink", "ins", "moveTo", "smartTag", "customXml", "fldSimple", "dir", "bdo":
				b.inline(n, c, append(slices.Clip(chain), c), inNote)
				continue
			case "sdt":
				if content := c.Child(nsW, "sdtContent"); !content.IsZero() {
					b.inline(n, content, append(slices.Clip(chain), c), inNote)
					continue
				}
			case "del", "moveFrom":
				object(c, chain, true)
				continue
			}
		}
		b.object(n, c, chain, inNote)
	}
}

// object adds an element that is copied whole.
func (b *wordBinder) object(n *node, c markup.Node, chain []markup.Node, inNote bool) {
	s := &wordSeg{chain: chain, el: c}
	seg := segment{object: true, ref: s}
	name := c.Name()
	switch name.Space {
	case nsW:
		switch name.Local {
		case "bookmarkStart", "bookmarkEnd", "proofErr", "commentRangeStart", "commentRangeEnd", "lastRenderedPageBreak",
			"permStart", "permEnd", "softHyphen":
		default:
			seg.keeps = true
		}
		if kind, ok := noteKinds[name.Local]; ok && !inNote {
			id, _ := c.Attr(nsW, "id")
			if note := b.notes[noteKey{kind, id}]; note != nil {
				note.referenced = true
				s.note = note.key
				seg.subs = []*node{note.tree}
			}
		}
	case nsM, nsMC:
		seg.keeps = true
	}
	if seg.keeps {
		p := n.ref.(*wordRef).part
		for _, box := range textBoxes(c, false) {
			s.boxes = append(s.boxes, box)
			tree := b.container(p, box, box, inNote)
			b.boxes[box] = tree
			seg.subs = append(seg.subs, tree)
		}
	}
	seg.size = len(c.XML())
	n.segments = append(n.segments, seg)
}

// textBoxes returns the outermost text box contents inside n. Those of a
// fallback for older programs are left out unless fallback is set.
func textBoxes(n markup.Node, fallback bool) []markup.Node {
	var boxes []markup.Node
	var walk func(markup.Node)
	walk = func(n markup.Node) {
		for c := range n.Elements() {
			switch {
			case isW(c, "txbxContent"):
				boxes = append(boxes, c)
			case !fallback && c.Is(nsMC, "Fallback"):
			default:
				walk(c)
			}
		}
	}
	walk(n)
	return boxes
}

func (b *wordBinder) stories() []*node {
	var roots []*node
	for _, p := range b.parts {
		if p.root != nil {
			roots = append(roots, p.root)
		}
		for _, n := range p.notes {
			if !n.referenced {
				roots = append(roots, n.tree)
			}
		}
	}
	return roots
}

// ancestor returns the nearest of n and its ancestors with the role.
func ancestor(n *node, r role) *node {
	for n != nil && n.role != r {
		n = n.parent
	}
	return n
}

func outermostTable(n *node) *node {
	var t *node
	for p := n; p != nil; p = p.parent {
		if p.role == roleTable {
			t = p
		}
	}
	return t
}

func paragraphSpan(a, b *node) span {
	p := commonParent(a, b)
	return span{parent: p, first: childOf(p, a).index, last: childOf(p, b).index}
}

func (b *wordBinder) isBody(n *node) bool {
	return len(b.parts) > 0 && n == b.parts[0].root
}

// endsSection reports whether a child of the body ends a section.
func endsSection(n *node) bool { return n.unit && n.keep }

// sectionSpan covers the whole sections of two children of the body.
func sectionSpan(body *node, i, j int) span {
	for i > 0 && !endsSection(body.kids[i-1]) {
		i--
	}
	for j < len(body.kids)-1 && !endsSection(body.kids[j]) {
		j++
	}
	return span{parent: body, first: i, last: j, whole: true, section: !endsSection(body.kids[j])}
}

// span implements the scopes of a word-processing document.
func (b *wordBinder) span(hint string, x, y *node) (span, bool) {
	switch hint {
	case "paragraph":
		s := paragraphSpan(x, y)
		s.whole = true
		return s, true
	case "row", "table-row":
		rx, ry := ancestor(x, roleRow), ancestor(y, roleRow)
		if rx == nil || ry == nil {
			return span{}, false
		}
		s := paragraphSpan(rx, ry)
		if rx == ry {
			s = span{parent: rx.parent, first: rx.index, last: rx.index}
		}
		s.whole = true
		return s, ancestor(s.parent, roleTable) != nil
	case "table":
		tx, ty := outermostTable(x), outermostTable(y)
		if tx == nil || ty == nil || tx.parent != ty.parent {
			return span{}, false
		}
		return span{parent: tx.parent, first: tx.index, last: ty.index, whole: true}, true
	case "section":
		root := x
		for root.parent != nil {
			root = root.parent
		}
		if !b.isBody(root) {
			return span{}, false
		}
		return sectionSpan(root, childOf(root, x).index, childOf(root, y).index), true
	}
	if x == y {
		return span{inline: true}, true
	}
	common := commonParent(x, y)
	// Cells of one row make the block a matter of the whole row.
	for p := common; p != nil && p.role != roleCell; p = p.parent {
		if p.role == roleRow {
			return span{parent: p.parent, first: p.index, last: p.index, whole: true}, true
		}
		if p.role == roleTable {
			break
		}
	}
	s := paragraphSpan(x, y)
	switch {
	case common.role == roleTable:
		s.whole = true
	case b.isBody(common):
		for i := s.first; i < s.last; i++ {
			if endsSection(common.kids[i]) {
				return sectionSpan(common, s.first, s.last), true
			}
		}
	}
	return s, true
}

// bodySection returns the section properties of the last section.
func (b *wordBinder) bodySection() string {
	body := b.parts[0].root.ref.(*wordRef).el
	return string(body.Child(nsW, "sectPr").XML())
}

// dirty reports whether rendering can change the tree.
func dirty(n *node) bool {
	for _, k := range n.kids {
		if dirty(k) {
			return true
		}
	}
	return dirtyUnit(n)
}

func dirtyUnit(n *node) bool {
	for _, t := range n.tokens {
		switch t.kind {
		case tokText:
		case tokObject:
			if slices.ContainsFunc(n.segments[t.seg].subs, dirty) {
				return true
			}
		default:
			return true
		}
	}
	return false
}

// startTag writes the start tag of an element, without its end.
func startTag(w *strings.Builder, el markup.Node) {
	w.WriteByte('<')
	w.WriteString(el.QName())
	for a := range el.Attrs() {
		w.WriteByte(' ')
		if a.Prefix != "" {
			w.WriteString(a.Prefix)
			w.WriteByte(':')
		}
		w.WriteString(a.Name.Local)
		w.WriteString(`="`)
		w.WriteString(markup.Escape(a.Value))
		w.WriteByte('"')
	}
}

func openTag(w *strings.Builder, el markup.Node) {
	startTag(w, el)
	w.WriteByte('>')
}

func closeTag(w *strings.Builder, el markup.Node) {
	w.WriteString("</")
	w.WriteString(el.QName())
	w.WriteByte('>')
}

// render writes the document for one rendering.
func (b *wordBinder) render(r *run, out io.Writer) error {
	d, err := document.OpenBytes(b.data, document.WithLimits(b.t.cfg.lim.File))
	if err != nil {
		return err
	}
	if f := b.t.cfg.output; f != 0 {
		if err := d.SetFormat(f); err != nil {
			return err
		}
	}
	c := newComposer(r, b, d)
	var rewritten []*written
	// The body and headers are rendered first: they call for the notes.
	for _, p := range b.parts {
		if p.root == nil {
			continue
		}
		c.part = p
		outs := r.renderRange(p.root, p.root.lo, p.root.hi, nil)
		if r.stopped() {
			return r.err
		}
		xml := c.story(p, outs)
		if dirty(p.root) {
			w, err := c.replace(p, xml)
			if err != nil {
				return err
			}
			rewritten = append(rewritten, w)
		}
		if r.stopped() {
			return r.err
		}
	}
	for _, p := range b.parts {
		if p.kind < footnotesPart {
			continue
		}
		c.part = p
		xml, changed := c.noteStory(p)
		if r.stopped() {
			return r.err
		}
		if changed {
			w, err := c.replace(p, xml)
			if err != nil {
				return err
			}
			rewritten = append(rewritten, w)
		}
	}
	if err := c.err; err != nil {
		return err
	}
	for _, chart := range b.charts {
		if err := chart.render(r, d.Package()); err != nil || r.stopped() {
			return cmp.Or(err, r.err)
		}
	}
	for _, w := range rewritten {
		w.part.SetData(w.doc.Bytes())
	}
	_, err = d.WriteToContext(r.ctx, out)
	return err
}
