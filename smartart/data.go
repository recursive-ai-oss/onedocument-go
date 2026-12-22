package smartart

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// point is a dgm:pt (ECMA-376 Part 1, 21.4.3.5).
type point struct {
	id, typ string
	node    markup.Node
}

// connection is a dgm:cxn (21.4.3.2).
type connection struct {
	typ, src, dst, par, sib string
	srcOrd                  int64
	node                    markup.Node
}

// dnode is a point in the tree: the document, a node, or one of the two
// transitions that belong to the connection of a node to its parent.
type dnode struct {
	id, typ  string
	pt       *point // nil for a transition the file does not have
	parent   *dnode
	kids     []*dnode
	par, sib *dnode
	// of is the node a transition belongs to.
	of           *dnode
	depth, index int
}

type model struct {
	doc    *markup.Document
	ptLst  markup.Node
	cxnLst markup.Node
	points map[string]*point
	order  []*point
	cxns   []*connection

	// The tree, rebuilt after each edit.
	root  *dnode
	nodes map[string]*dnode
}

func dgm(n markup.Node, local string) markup.Node {
	for c := range n.Elements() {
		if c.LocalName() == local && markup.Canonical(c.NamespaceURI()) == nsDGM {
			return c
		}
	}
	return markup.Node{}
}

func attr(n markup.Node, name string) string {
	v, _ := n.Attr("", name)
	return v
}

func readModel(doc *markup.Document) (*model, error) {
	root := doc.Root()
	if root.LocalName() != "dataModel" || markup.Canonical(root.NamespaceURI()) != nsDGM {
		return nil, formatError("the data part is not a data model")
	}
	m := &model{doc: doc, ptLst: dgm(root, "ptLst"), cxnLst: dgm(root, "cxnLst")}
	return m, m.load()
}

func (m *model) load() error {
	m.points, m.order, m.cxns = map[string]*point{}, nil, nil
	for n := range m.ptLst.Elements() {
		if n.LocalName() != "pt" {
			continue
		}
		if len(m.order) >= maxPoints {
			return limitError("the data model has too many points")
		}
		p := &point{id: attr(n, "modelId"), typ: cmp.Or(attr(n, "type"), "node"), node: n}
		if _, dup := m.points[p.id]; dup {
			continue
		}
		m.points[p.id] = p
		m.order = append(m.order, p)
	}
	for n := range m.cxnLst.Elements() {
		if n.LocalName() != "cxn" {
			continue
		}
		if len(m.cxns) >= 3*maxPoints {
			return limitError("the data model has too many connections")
		}
		c := &connection{typ: cmp.Or(attr(n, "type"), "parOf"), src: attr(n, "srcId"), dst: attr(n, "destId"),
			par: attr(n, "parTransId"), sib: attr(n, "sibTransId"), node: n}
		c.srcOrd, _ = strconv.ParseInt(attr(n, "srcOrd"), 10, 64)
		m.cxns = append(m.cxns, c)
	}
	return m.build()
}

// build makes the tree of the parOf connections under the document point,
// children in the order of srcOrd. A point that two connections name as a
// child is taken once, so the tree has no cycles.
func (m *model) build() error {
	m.root, m.nodes = nil, map[string]*dnode{}
	var doc *point
	for _, p := range m.order {
		if p.typ == "doc" {
			doc = p
			break
		}
	}
	if doc == nil {
		return formatError("the data model has no document point")
	}
	children := map[string][]*connection{}
	for _, c := range m.cxns {
		if c.typ == "parOf" {
			children[c.src] = append(children[c.src], c)
		}
	}
	m.root = &dnode{id: doc.id, typ: "doc", pt: doc}
	m.nodes[doc.id] = m.root
	queue := []*dnode{m.root}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		cs := children[n.id]
		slices.SortStableFunc(cs, func(a, b *connection) int { return cmp.Compare(a.srcOrd, b.srcOrd) })
		for _, c := range cs {
			p := m.points[c.dst]
			if p == nil || m.nodes[c.dst] != nil || p.typ != "node" && p.typ != "asst" {
				continue
			}
			if n.depth+1 >= maxDepth {
				return limitError("the data model is too deep")
			}
			k := &dnode{id: p.id, typ: p.typ, pt: p, parent: n, depth: n.depth + 1, index: len(n.kids)}
			k.par = &dnode{id: c.par, typ: "parTrans", pt: m.points[c.par], parent: n, of: k, depth: k.depth}
			k.sib = &dnode{id: c.sib, typ: "sibTrans", pt: m.points[c.sib], parent: n, of: k, depth: k.depth}
			n.kids = append(n.kids, k)
			m.nodes[p.id] = k
			queue = append(queue, k)
		}
	}
	return nil
}

// paragraphs returns the a:p elements of a point's text.
func (p *point) paragraphs() []markup.Node {
	if p == nil {
		return nil
	}
	var out []markup.Node
	for c := range dgm(p.node, "t").Elements() {
		if c.LocalName() == "p" {
			out = append(out, c)
		}
	}
	return out
}

// paragraphText is the text of an a:p: its runs, fields and breaks.
func paragraphText(p markup.Node) string {
	var b strings.Builder
	for c := range p.Elements() {
		switch c.LocalName() {
		case "r", "fld":
			for t := range c.Elements() {
				if t.LocalName() == "t" {
					b.WriteString(t.Text())
				}
			}
		case "br":
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func (p *point) text() string {
	ps := p.paragraphs()
	lines := make([]string, len(ps))
	for i, n := range ps {
		lines[i] = paragraphText(n)
	}
	return strings.Join(lines, "\n")
}

// drawingRel is the relationship id of the stored drawing, "" for none.
func (m *model) drawingRel() string {
	if n := m.drawingExt(); !n.IsZero() {
		return attr(n, "relId")
	}
	return ""
}

func (m *model) drawingExt() markup.Node {
	for ext := range dgm(m.doc.Root(), "extLst").Elements() {
		for c := range ext.Elements() {
			if c.LocalName() == "dataModelExt" && c.NamespaceURI() == nsDSP {
				return c
			}
		}
	}
	return markup.Node{}
}
