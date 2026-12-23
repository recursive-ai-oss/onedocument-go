package document

import (
	"iter"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Paragraph is a paragraph (w:p). It is a small value; two values are equal when
// they are the same paragraph.
type Paragraph struct {
	d    *Document
	part *opc.Part
	node markup.Node
}

func (Paragraph) isBlock() {}

// Node returns the w:p element.
func (p Paragraph) Node() markup.Node { return p.node }

// IsZero reports whether p is no paragraph.
func (p Paragraph) IsZero() bool { return p.node.IsZero() }

// Part returns the part that holds the paragraph.
func (p Paragraph) Part() *opc.Part { return p.part }

// Runs iterates over the runs in order, including those inside hyperlinks,
// simple fields, content controls, smart tags and tracked insertions. Runs of
// deleted and moved-away text are not among them.
func (p Paragraph) Runs() iter.Seq[Run] {
	return func(yield func(Run) bool) {
		p.walkInline(func(r Run, _ markup.Node) bool { return r.node.IsZero() || yield(r) })
	}
}

// walkInline visits the runs and the equations of the paragraph in order.
func (p Paragraph) walkInline(visit func(r Run, math markup.Node) bool) {
	walk(p.node, func(n markup.Node) bool {
		switch name := n.Name(); {
		case name.Space == nsW && name.Local == "r":
			return visit(Run{p, n}, markup.Node{})
		case name.Space == nsM && (name.Local == "oMath" || name.Local == "oMathPara"):
			return visit(Run{}, n)
		}
		return true
	})
}

// Items iterates over the content of the paragraph in order: the items of every
// run, each with its run, and equations, each with the zero Run.
func (p Paragraph) Items() iter.Seq2[Run, Item] {
	return func(yield func(Run, Item) bool) {
		p.walkInline(func(r Run, math markup.Node) bool {
			if !math.IsZero() {
				return yield(Run{}, Item{Kind: MathItem, d: p.d, part: p.part, node: math})
			}
			for it := range r.Items() {
				if !yield(r, it) {
					return false
				}
			}
			return true
		})
	}
}

// Text returns the text of the paragraph as it reads: tabs and breaks as "\t"
// and "\n", the results of fields but not their codes, and no deleted text.
func (p Paragraph) Text() string {
	var b strings.Builder
	x := extractor{d: p.d, noBoxes: true}
	x.paragraph(&b, p)
	return b.String()
}

// pPr returns the paragraph properties element.
func (p Paragraph) pPr() markup.Node { return p.node.Child(nsW, "pPr") }

// StyleID returns the id of the style the paragraph names, or "" for the
// default paragraph style.
func (p Paragraph) StyleID() string {
	id, _ := childVal(p.pPr(), "pStyle")
	return id
}

// SetStyle sets the paragraph style by its id or its name. An empty string
// removes the reference. A built-in style the document lacks is added, as by
// [Styles.AddBuiltIn]; any other name the document has no paragraph style for
// is an error matching [diag.ErrInvalid].
func (p Paragraph) SetStyle(idOrName string) error {
	if idOrName == "" {
		return p.editProps(func(pPr markup.Node) error { return removeAll(pPr, "pStyle") })
	}
	s, err := p.d.Styles().named(idOrName, ParagraphStyle)
	if err != nil {
		return err
	}
	return p.editProps(func(pPr markup.Node) error {
		return replaceChild(pPr, pPrOrder, "pStyle", writer(pPr).el("pStyle", "", "val", s.ID))
	})
}

// editProps edits the paragraph properties, creating the element for it and
// removing it again if it is left empty.
func (p Paragraph) editProps(edit func(pPr markup.Node) error) error {
	pPr, err := ensureFirst(p.node, "pPr")
	if err != nil {
		return err
	}
	if err := edit(pPr); err != nil {
		return err
	}
	return dropEmpty(pPr)
}

func dropEmpty(n markup.Node) error {
	if !n.FirstElement().IsZero() {
		return nil
	}
	for range n.Attrs() {
		return nil
	}
	return n.Remove()
}

// Direct returns the formatting the paragraph itself states.
func (p Paragraph) Direct() ParagraphProperties { return parseParagraphProperties(p.pPr()) }

// SetFormat applies every property that is set in props as direct formatting,
// and leaves the others as they are. The Style field names a style id and is
// not checked; see [Paragraph.SetStyle].
func (p Paragraph) SetFormat(props ParagraphProperties) error {
	return p.editProps(func(pPr markup.Node) error { return writeParagraphProperties(pPr, props) })
}

// ClearFormat removes the direct formatting of the paragraph. The style, the
// list membership and section properties stay.
func (p Paragraph) ClearFormat() error {
	if p.pPr().IsZero() {
		return nil
	}
	return p.editProps(func(pPr markup.Node) error {
		for c := range pPr.Elements() {
			switch wName(c) {
			case "", "pStyle", "numPr", "sectPr", "rPr", "pPrChange", "cnfStyle":
			default:
				if err := c.Remove(); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// SetMarkFormat applies direct formatting to the paragraph mark, which also
// formats the list label.
func (p Paragraph) SetMarkFormat(props RunProperties) error {
	return p.editProps(func(pPr markup.Node) error {
		rPr, err := ensure(pPr, pPrOrder, "rPr")
		if err != nil {
			return err
		}
		return writeRunProperties(rPr, props)
	})
}

// SetList makes the paragraph an item of the list numID, as returned by
// [Numbering.AddList], at the level from 0 to 8.
func (p Paragraph) SetList(numID, level int) error {
	if level < 0 || level > 8 {
		return invalid("docx.list-level", "a list level is 0 to 8")
	}
	if _, ok := p.d.Numbering().List(numID); !ok {
		return invalid("docx.num-missing", "no list "+itoa(numID))
	}
	return p.editProps(func(pPr markup.Node) error {
		t := writer(pPr)
		return replaceChild(pPr, pPrOrder, "numPr", t.el("numPr", t.el("ilvl", "", "val", itoa(level))+t.el("numId", "", "val", itoa(numID))))
	})
}

// RemoveList takes the paragraph out of any list, including one its style
// supplies.
func (p Paragraph) RemoveList() error {
	if err := p.editProps(func(pPr markup.Node) error { return removeAll(pPr, "numPr") }); err != nil {
		return err
	}
	if p.Format().NumID == 0 {
		return nil
	}
	return p.editProps(func(pPr markup.Node) error {
		t := writer(pPr)
		return replaceChild(pPr, pPrOrder, "numPr", t.el("numPr", t.el("numId", "", "val", "0")))
	})
}

// AddRun appends a run holding text and returns it; tabs, line feeds and form
// feeds become tabs, line breaks and page breaks.
func (p Paragraph) AddRun(text string) (Run, error) {
	t := writer(p.node)
	n, err := p.node.AppendXML(t.el("r", t.runContent(text, "t")))
	if err != nil {
		return Run{}, err
	}
	return Run{p, n}, nil
}

// contentElements are the children of a paragraph that carry content, as
// opposed to properties and range markers.
var contentElements = map[string]bool{"r": true, "hyperlink": true, "fldSimple": true, "ins": true, "del": true,
	"moveFrom": true, "moveTo": true, "sdt": true, "smartTag": true, "customXml": true, "dir": true, "bdo": true}

// SetText replaces the content of the paragraph with one run holding text, in
// the formatting of the first run. Paragraph properties, bookmarks and comment
// ranges stay.
func (p Paragraph) SetText(text string) error {
	rPr := ""
	var first Run
	for r := range p.Runs() {
		if !r.node.Child(nsW, "commentReference").IsZero() {
			continue
		}
		if n := r.rPr(); !n.IsZero() {
			rPr = string(n.XML())
		}
		first = r
		break
	}
	// A first run of the paragraph itself is kept, with what else it says.
	keep := text != "" && !first.IsZero() && first.node.Parent() == p.node
	var old, anchors []markup.Node
	for c := range p.node.Elements() {
		name := c.Name()
		if (!keep || c != first.node) && (name.Space == nsW && contentElements[name.Local] || name.Space == nsM || name.Space == nsMC) {
			// The run that anchors a comment stays, after the new text.
			if isW(c, "r") && !c.Child(nsW, "commentReference").IsZero() {
				anchors = append(anchors, c)
				continue
			}
			old = append(old, c)
		}
	}
	if err := p.d.release(p.part, old); err != nil {
		return err
	}
	var links []string
	for _, c := range old {
		if id, ok := c.Attr(nsR, "id"); ok && isW(c, "hyperlink") {
			links = append(links, id)
		}
		for n := range c.Descendants() {
			if id, ok := n.Attr(nsR, "id"); ok && isW(n, "hyperlink") {
				links = append(links, id)
			}
		}
	}
	for _, c := range old {
		if err := c.Remove(); err != nil {
			return err
		}
	}
	for _, id := range links {
		if err := dropRelationship(p.part, p.node.Document().Root(), id); err != nil {
			return err
		}
	}
	defer func() {
		for _, a := range anchors {
			// Moving a child to the end of its own parent cannot fail.
			_ = p.node.AppendChild(a)
		}
	}()
	if text == "" {
		return nil
	}
	if keep {
		return first.SetText(text)
	}
	t := writer(p.node)
	_, err := p.node.AppendXML(t.el("r", rPr+t.runContent(text, "t")))
	return err
}

// InsertBefore inserts a paragraph holding text before this one, with the same
// paragraph properties apart from any section break.
func (p Paragraph) InsertBefore(text string) (Paragraph, error) { return p.insert(text, false) }

// InsertAfter is [Paragraph.InsertBefore] after this paragraph. A section break
// held by this paragraph moves to the new one, which then ends the section.
func (p Paragraph) InsertAfter(text string) (Paragraph, error) { return p.insert(text, true) }

func (p Paragraph) insert(text string, after bool) (Paragraph, error) {
	t := writer(p.node)
	props := ""
	var sect markup.Node
	if pPr := p.pPr(); !pPr.IsZero() {
		var b strings.Builder
		for c := range pPr.Elements() {
			switch wName(c) {
			case "sectPr":
				sect = c
			case "pPrChange":
			default:
				b.Write(c.XML())
			}
		}
		if b.Len() > 0 {
			props = t.el("pPr", b.String())
		}
	}
	insert := p.node.InsertXMLBefore
	if after {
		insert = p.node.InsertXMLAfter
	}
	n, err := insert(t.paragraph(text, props))
	if err != nil {
		return Paragraph{}, err
	}
	q := Paragraph{p.d, p.part, n}
	if after && !sect.IsZero() {
		pPr, err := ensureFirst(n, "pPr")
		if err == nil {
			err = pPr.AppendChild(sect)
		}
		if err != nil {
			return q, err
		}
	}
	return q, nil
}

// Remove deletes the paragraph. A table cell must keep a paragraph, so the only
// block of a cell, header, footer, note or comment is emptied instead.
func (p Paragraph) Remove() error {
	parent := p.node.Parent()
	if wName(parent) != "body" && child(parent, "tbl").IsZero() {
		n := 0
		for c := range parent.Elements() {
			if isW(c, "p") {
				n++
			}
		}
		if n == 1 {
			return p.SetText("")
		}
	}
	return p.d.removeNode(p.part, p.node)
}

// TextBoxes iterates over the stories of the text boxes anchored in the
// paragraph, DrawingML and VML alike. A box that a file holds twice, for newer
// and older readers, is yielded once.
func (p Paragraph) TextBoxes() iter.Seq[*Story] {
	return func(yield func(*Story) bool) {
		if !mayHoldBoxes(p.node) {
			return
		}
		p.walkInline(func(r Run, _ markup.Node) bool {
			if r.node.IsZero() {
				return true
			}
			for c := range kids(r.node) {
				switch wName(c) {
				case "drawing", "pict", "object":
					for _, box := range findBoxes(c) {
						if !yield(&Story{container{p.d, p.part, box}, TextBoxStory, 0}) {
							return false
						}
					}
				}
			}
			return true
		})
	}
}

// mayHoldBoxes reports false when no text box is anywhere in the part that
// holds n, which spares a search of every paragraph.
func mayHoldBoxes(n markup.Node) bool {
	d := n.Document()
	return d != nil && d.MayContain("txbxContent")
}

// findBoxes returns the w:txbxContent elements below n, not looking inside
// them.
func findBoxes(n markup.Node) []markup.Node {
	var out []markup.Node
	stack := pushKids(nil, n)
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if isW(c, "txbxContent") {
			out = append(out, c)
			continue
		}
		stack = pushKids(stack, c)
	}
	return out
}

// syncTextBoxes copies the content of edited text boxes into the copy of the
// box that older readers use (the mc:Fallback branch).
func (d *Document) syncTextBoxes() error {
	d.mu.Lock()
	trees := append([]*tree(nil), d.parsed...)
	d.mu.Unlock()
	for _, t := range trees {
		if t.doc.Version() == t.flushed {
			continue
		}
		var alts []markup.Node
		for n := range t.doc.Root().Descendants() {
			if n.Is(nsMC, "AlternateContent") {
				alts = append(alts, n)
			}
		}
		for _, alt := range alts {
			fallback := alt.Child(nsMC, "Fallback")
			choice := alt.Child(nsMC, "Choice")
			if fallback.IsZero() || choice.IsZero() {
				continue
			}
			from, to := findBoxes(choice), findBoxes(fallback)
			if len(from) != len(to) {
				continue
			}
			for i, src := range from {
				if !src.Edited() {
					continue
				}
				var b strings.Builder
				for c := range src.Elements() {
					b.Write(c.XML())
				}
				if inner(to[i]) == b.String() {
					continue
				}
				var old []markup.Node
				for c := range to[i].Elements() {
					old = append(old, c)
				}
				if _, err := to[i].AppendXML(b.String()); err != nil {
					// A prefix declared only around the newer copy: the older
					// one keeps what it had.
					d.once("docx.textbox-copy", t.part.Name(), err.Error())
					continue
				}
				for _, c := range old {
					if err := c.Remove(); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func inner(n markup.Node) string {
	var b strings.Builder
	for c := range n.Elements() {
		b.Write(c.XML())
	}
	return b.String()
}
