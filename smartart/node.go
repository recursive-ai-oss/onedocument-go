package smartart

import (
	"errors"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// Node is a node of the data model. It stays valid through edits until it is
// removed. The zero Node is no node.
type Node struct {
	d  *Diagram
	id string
}

// Root returns the document node, under which the nodes of the diagram are.
// It has no text of its own and cannot be changed or removed.
func (d *Diagram) Root() Node { return Node{d, d.data.root.id} }

func (n Node) tree() *dnode {
	if n.d == nil {
		return nil
	}
	return n.d.data.nodes[n.id]
}

// IsZero reports whether n is no node, or one that has been removed.
func (n Node) IsZero() bool { return n.tree() == nil }

// Children returns the nodes under n, in their order.
func (n Node) Children() []Node {
	t := n.tree()
	if t == nil {
		return nil
	}
	out := make([]Node, len(t.kids))
	for i, k := range t.kids {
		out[i] = Node{n.d, k.id}
	}
	return out
}

// Text returns the text of the node, paragraphs joined by a line feed.
func (n Node) Text() string {
	if t := n.tree(); t != nil && t.typ != "doc" {
		return t.pt.text()
	}
	return ""
}

// Assistant reports an assistant of an organization chart.
func (n Node) Assistant() bool {
	t := n.tree()
	return t != nil && t.typ == "asst"
}

var errNoNode = errors.New("smartart: no such node")

func invalid(msg string) error {
	return diag.NewError(diag.ErrInvalid, "smartart.edit", diag.Location{}, msg)
}

// SetText replaces the text of the node; each line becomes a paragraph. The
// formatting of the first run of the old text and of each paragraph stays.
// Characters that XML cannot hold become U+FFFD.
func (n Node) SetText(text string) error {
	t := n.tree()
	if t == nil {
		return errNoNode
	}
	if t.typ == "doc" {
		return invalid("the document node has no text")
	}
	var props string
	var paragraphs []string
	old := t.pt.paragraphs()
	for _, p := range old {
		var pPr string
		for c := range p.Elements() {
			switch c.LocalName() {
			case "pPr":
				pPr = string(c.XML())
			case "r":
				for r := range c.Elements() {
					if r.LocalName() == "rPr" && props == "" {
						props = string(r.XML())
					}
				}
			}
		}
		paragraphs = append(paragraphs, pPr)
	}
	body := dgm(t.pt.node, "t")
	if body.IsZero() {
		var err error
		frag := `<dgm:t xmlns:dgm="` + nsDGM + `" xmlns:a="` + nsA + `"><a:bodyPr/><a:lstStyle/></dgm:t>`
		// t follows prSet and spPr and precedes extLst.
		if ext := dgm(t.pt.node, "extLst"); !ext.IsZero() {
			body, err = ext.InsertXMLBefore(frag)
		} else {
			body, err = t.pt.node.AppendXML(frag)
		}
		if err != nil {
			return err
		}
	}
	if err := n.d.changing(); err != nil {
		return err
	}
	for _, p := range old {
		if err := p.Remove(); err != nil {
			return err
		}
	}
	for i, line := range strings.Split(text, "\n") {
		var pPr string
		if i < len(paragraphs) {
			pPr = paragraphs[i]
		}
		if _, err := body.AppendXML(paragraphXML(pPr, props, line)); err != nil {
			return err
		}
	}
	// The point is no longer a placeholder (21.4.3.4).
	if pr := dgm(t.pt.node, "prSet"); !pr.IsZero() {
		pr.RemoveAttr("", "phldr")
	}
	return nil
}

func paragraphXML(pPr, rPr, line string) string {
	prefix := `<a:p xmlns:a="` + nsA + `">` + pPr
	if line == "" {
		return prefix + `<a:endParaRPr lang="en-US"/></a:p>`
	}
	return prefix + `<a:r>` + rPr + `<a:t>` + markup.Escape(line) + `</a:t></a:r></a:p>`
}

// ids makes model ids that the data model does not use yet.
func (m *model) ids() func() string {
	var highest uint64
	for _, p := range m.order {
		if v, err := strconv.ParseUint(p.id, 10, 31); err == nil {
			highest = max(highest, v)
		}
	}
	for _, c := range m.cxns {
		if v, err := strconv.ParseUint(attr(c.node, "modelId"), 10, 31); err == nil {
			highest = max(highest, v)
		}
	}
	return func() string {
		highest++
		return strconv.FormatUint(highest, 10)
	}
}

// Insert adds a node with the text as the child of n at index, which is
// limited to the range of its children, and returns it.
func (n Node) Insert(index int, text string) (Node, error) {
	t := n.tree()
	if t == nil {
		return Node{}, errNoNode
	}
	m := n.d.data
	if t.depth+1 >= maxDepth || len(m.order)+3 > maxPoints {
		return Node{}, limitError("the data model is full")
	}
	if err := n.d.changing(); err != nil {
		return Node{}, err
	}
	index = max(0, min(index, len(t.kids)))
	next := m.ids()
	id, par, sib, cxn := next(), next(), next(), next()
	ns := `xmlns:dgm="` + nsDGM + `" xmlns:a="` + nsA + `"`
	empty := `<dgm:prSet/><dgm:spPr/><dgm:t><a:bodyPr/><a:lstStyle/><a:p><a:endParaRPr lang="en-US"/></a:p></dgm:t></dgm:pt>`
	fragments := []string{
		`<dgm:pt ` + ns + ` modelId="` + id + `">` + empty,
		`<dgm:pt ` + ns + ` modelId="` + par + `" type="parTrans" cxnId="` + cxn + `">` + empty,
		`<dgm:pt ` + ns + ` modelId="` + sib + `" type="sibTrans" cxnId="` + cxn + `">` + empty,
	}
	for _, f := range fragments {
		if _, err := m.ptLst.AppendXML(f); err != nil {
			return Node{}, err
		}
	}
	if err := m.renumber(t, index, ""); err != nil {
		return Node{}, err
	}
	_, err := m.cxnLst.AppendXML(`<dgm:cxn ` + ns + ` modelId="` + cxn + `" srcId="` + markup.Escape(t.id) +
		`" destId="` + id + `" srcOrd="` + strconv.Itoa(index) + `" destOrd="0" parTransId="` + par + `" sibTransId="` + sib + `"/>`)
	if err != nil {
		return Node{}, err
	}
	if err := m.load(); err != nil {
		return Node{}, err
	}
	out := Node{n.d, id}
	if text != "" {
		err = out.SetText(text)
	}
	return out, err
}

// renumber gives the children of parent, without the one with the id skip,
// the srcOrd values 0 up, leaving a gap at index when it is not negative
// ([MS-OI29500] 21.4.3.2).
func (m *model) renumber(parent *dnode, gap int, skip string) error {
	order := map[string]int{}
	i := 0
	for _, k := range parent.kids {
		if k.id == skip {
			continue
		}
		if i == gap {
			i++
		}
		order[k.id] = i
		i++
	}
	for _, c := range m.cxns {
		if v, ok := order[c.dst]; ok && c.typ == "parOf" && c.src == parent.id {
			if err := c.node.SetAttr("", "srcOrd", strconv.Itoa(v)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Remove takes the node and all under it out of the data model, with their
// transitions and the points that present them.
func (n Node) Remove() error {
	t := n.tree()
	if t == nil {
		return errNoNode
	}
	if t.typ == "doc" {
		return invalid("the document node cannot be removed")
	}
	if err := n.d.changing(); err != nil {
		return err
	}
	m := n.d.data
	gone := map[string]bool{}
	for queue := []*dnode{t}; len(queue) > 0; {
		k := queue[0]
		queue = append(queue[1:], k.kids...)
		gone[k.id] = true
		// A transition the file has no point for has nothing to take out.
		for _, tr := range []*dnode{k.par, k.sib} {
			if tr.pt != nil {
				gone[tr.id] = true
			}
		}
	}
	// The points that present a removed one go with it.
	for _, p := range m.order {
		if p.typ == "pres" && gone[attr(dgm(p.node, "prSet"), "presAssocID")] {
			gone[p.id] = true
		}
	}
	if err := m.renumber(t.parent, -1, t.id); err != nil {
		return err
	}
	for _, c := range m.cxns {
		if gone[c.src] || gone[c.dst] {
			if err := c.node.Remove(); err != nil {
				return err
			}
		}
	}
	for _, p := range m.order {
		if gone[p.id] && p.typ != "doc" {
			if err := p.node.Remove(); err != nil {
				return err
			}
		}
	}
	return m.load()
}

// Move makes the node, with all under it, the child of parent at index, which
// counts the other children of parent and is limited to their range. A node
// cannot move under itself.
func (n Node) Move(parent Node, index int) error {
	t, p := n.tree(), parent.tree()
	if t == nil || p == nil || parent.d != n.d {
		return errNoNode
	}
	if t.typ == "doc" {
		return invalid("the document node cannot be moved")
	}
	for a := p; a != nil; a = a.parent {
		if a == t {
			return invalid("a node cannot move under itself")
		}
	}
	deepest := 0
	for queue := []*dnode{t}; len(queue) > 0; {
		k := queue[0]
		queue = append(queue[1:], k.kids...)
		deepest = max(deepest, k.depth-t.depth)
	}
	if p.depth+1+deepest >= maxDepth {
		return limitError("the data model would be too deep")
	}
	if err := n.d.changing(); err != nil {
		return err
	}
	m := n.d.data
	others := len(p.kids)
	if t.parent == p {
		others--
	}
	index = max(0, min(index, others))
	var moved *connection
	for _, c := range m.cxns {
		if c.typ == "parOf" && c.src == t.parent.id && c.dst == t.id {
			moved = c
			break
		}
	}
	if moved == nil {
		return errNoNode
	}
	if t.parent != p {
		if err := m.renumber(t.parent, -1, t.id); err != nil {
			return err
		}
	}
	if err := m.renumber(p, index, t.id); err != nil {
		return err
	}
	if err := moved.node.SetAttr("", "srcId", p.id); err != nil {
		return err
	}
	if err := moved.node.SetAttr("", "srcOrd", strconv.Itoa(index)); err != nil {
		return err
	}
	return m.load()
}

// changing is called before the first change to the data model: the changed
// part is kept by the package, and the drawing, which would show the diagram
// as it was, goes.
func (d *Diagram) changing() error {
	if d.dirty {
		return nil
	}
	if f := d.frame; f != nil && f.pkg != nil {
		if p := f.pkg.Part(f.DataPart); p != nil {
			p.SetSource(d.data.doc)
		}
	}
	d.dirty = true
	return d.dropDrawing()
}

// dropDrawing removes the stored drawing and the data model's pointer to it.
func (d *Diagram) dropDrawing() error {
	d.parts.Drawing = nil
	ext := d.data.drawingExt()
	if ext.IsZero() {
		return nil
	}
	if f := d.frame; f != nil && f.pkg != nil {
		if name := f.drawingPart(attr(ext, "relId")); name != "" {
			rels, err := f.pkg.Part(f.Host).Relationships()
			if err != nil {
				return err
			}
			rels.Remove(attr(ext, "relId"))
			f.pkg.Remove(name)
		}
	}
	// The a:ext around it, and the list when nothing else is in it.
	wrapper := ext.Parent()
	list := wrapper.Parent()
	if err := wrapper.Remove(); err != nil {
		return err
	}
	if list.FirstElement().IsZero() {
		return list.Remove()
	}
	return nil
}
