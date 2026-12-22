package template

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// composer writes the XML of the rendered stories.
type composer struct {
	r    *run
	b    *wordBinder
	d    *document.Document
	part *wordPart
	ids  *idFixer
	// queue holds the renderings of each note, one for every reference in
	// document order.
	queue map[noteKey][]string
	err   error

	links  map[[2]string]string // part and URL to relationship id
	media  map[string]*opc.Part // picture data to its part
	images map[[2]string]string // part and media part to relationship id
	lists  map[string]string    // style names to ids
}

func newComposer(r *run, b *wordBinder, d *document.Document) *composer {
	return &composer{r: r, b: b, d: d, ids: newIDFixer(b.ids), queue: map[noteKey][]string{},
		links: map[[2]string]string{}, media: map[string]*opc.Part{}, images: map[[2]string]string{}, lists: map[string]string{}}
}

func (c *composer) fail(err error) {
	if c.err == nil {
		c.err = err
	}
}

// written is a part with its new content.
type written struct {
	part *opc.Part
	doc  *markup.Document
}

// replace gives a part a new root element and makes its identifiers unique.
func (c *composer) replace(p *wordPart, root string) (*written, error) {
	part := c.d.Package().Part(p.name)
	data, err := part.Data()
	if err != nil {
		return nil, err
	}
	// Rendered markup may be larger than what a file read from outside may
	// hold; the limit on output bounds it.
	lim := c.b.t.cfg.lim.File
	lim.MaxPartSize = max(lim.MaxPartSize, c.b.t.cfg.lim.MaxOutputSize*2)
	lim.MaxXMLNodes = max(lim.MaxXMLNodes, 1<<27)
	doc, err := markup.Parse(data, markup.WithLimits(lim), markup.WithPart(p.name))
	if err != nil {
		return nil, err
	}
	if _, err := doc.Root().ReplaceXML(root); err != nil {
		return nil, err
	}
	if err := c.ids.fix(doc.Root()); err != nil {
		return nil, err
	}
	return &written{part, doc}, nil
}

// story writes the root element of a body, header or footer part.
func (c *composer) story(p *wordPart, outs []*out) string {
	var w strings.Builder
	if p.kind != bodyPart {
		c.container(&w, p.root, outs)
		return w.String()
	}
	root := p.doc.Root()
	openTag(&w, root)
	for e := range root.Elements() {
		if isW(e, "body") {
			c.container(&w, p.root, outs)
		} else {
			w.Write(e.XML())
		}
	}
	closeTag(&w, root)
	return w.String()
}

// noteStory writes the root element of a part of notes and reports whether it
// differs from the template's.
func (c *composer) noteStory(p *wordPart) (string, bool) {
	var w strings.Builder
	root := p.doc.Root()
	changed := false
	openTag(&w, root)
	notes := map[string]*wordNote{}
	for _, n := range p.notes {
		notes[n.key.id] = n
	}
	for e := range root.Elements() {
		id, _ := e.Attr(nsW, "id")
		n := notes[id]
		if n == nil || n.el != e {
			w.Write(e.XML())
			continue
		}
		if !n.referenced {
			outs := c.r.renderRange(n.tree, n.tree.lo, n.tree.hi, nil)
			changed = changed || dirty(n.tree)
			c.container(&w, n.tree, outs)
			continue
		}
		copies := c.queue[n.key]
		assigned := c.ids.notes[n.key]
		changed = changed || dirty(n.tree) || len(copies) != 1 || len(assigned) == 1 && assigned[0] != id
		for i, xml := range copies {
			if i < len(assigned) && assigned[i] != id {
				// Only the id of the copy differs.
				xml = withID(xml, e, assigned[i])
			}
			w.WriteString(xml)
		}
	}
	closeTag(&w, root)
	return w.String(), changed
}

// withID changes the w:id in the start tag of a composed note.
func withID(xml string, el markup.Node, id string) string {
	for a := range el.Attrs() {
		if a.Name.Local == "id" && a.Name.Space == el.Name().Space {
			old := " " + a.Prefix + `:id="` + markup.Escape(a.Value) + `"`
			return strings.Replace(xml, old, " "+a.Prefix+`:id="`+id+`"`, 1)
		}
	}
	return xml
}

// container writes a node that holds others.
func (c *composer) container(w *strings.Builder, n *node, outs []*out) {
	ref := n.ref.(*wordRef)
	openTag(w, ref.el)
	wrapped := ref.content != ref.el
	if wrapped {
		for e := range ref.el.Elements() {
			if e != ref.content && isProperties(e) {
				w.Write(e.XML())
			}
		}
		openTag(w, ref.content)
	}
	// Properties stand before the content, but for the section properties of
	// the body.
	var after []markup.Node
	seen := false
	for e := range ref.content.Elements() {
		switch {
		case !isProperties(e):
			seen = true
		case seen || isW(e, "sectPr"):
			after = append(after, e)
		default:
			w.Write(e.XML())
		}
	}
	paragraph := c.children(w, outs)
	// A cell ends with a paragraph, and other stories are not empty.
	switch ref.content.LocalName() {
	case "tc":
		if !paragraph {
			c.emptyParagraph(w, ref.content)
		}
	case "body", "hdr", "ftr", "footnote", "endnote", "comment", "txbxContent":
		if len(outs) == 0 {
			c.emptyParagraph(w, ref.content)
		}
	}
	for _, e := range after {
		w.Write(e.XML())
	}
	if wrapped {
		closeTag(w, ref.content)
	}
	closeTag(w, ref.el)
}

func (c *composer) emptyParagraph(w *strings.Builder, like markup.Node) {
	p := prefixOf(like)
	w.WriteString("<" + p + "p/>")
}

// prefixOf returns the prefix of an element with its colon.
func prefixOf(el markup.Node) string {
	if p := el.Prefix(); p != "" {
		return p + ":"
	}
	return ""
}

// children writes outs and reports whether the last thing written is a
// paragraph.
func (c *composer) children(w *strings.Builder, outs []*out) (paragraph bool) {
	for _, o := range outs {
		if c.r.stopped() || c.err != nil {
			return paragraph
		}
		ref := o.src.ref.(*wordRef)
		extra := ""
		if o.sectionBreak {
			extra = c.b.bodySection()
		}
		switch {
		case o.src.unit && isW(ref.el, "p"):
			if c.paragraph(w, o, extra) {
				paragraph = true
			}
			continue
		case o.src.unit:
			// Carried content: it has no say in how a cell ends.
			w.Write(ref.el.XML())
		case o.src.role == roleTable && !slices.ContainsFunc(o.kids, holdsRow) && holdsRows(o.src):
			// All its rows went, and so does the table.
		default:
			c.container(w, o.src, o.kids)
			paragraph = false
			if ref.el.LocalName() == "sdt" || ref.el.LocalName() == "customXml" {
				paragraph = endsInParagraph(o.kids)
			}
		}
		if extra != "" {
			p := prefixOf(ref.el)
			w.WriteString("<" + p + "p><" + p + "pPr>" + extra + "</" + p + "pPr></" + p + "p>")
			paragraph = true
		}
	}
	return paragraph
}

func endsInParagraph(outs []*out) bool {
	if len(outs) == 0 {
		return false
	}
	o := outs[len(outs)-1]
	if o.src.unit {
		return isW(o.src.ref.(*wordRef).el, "p")
	}
	return o.src.role == roleNone && endsInParagraph(o.kids)
}

func holdsRow(o *out) bool {
	return o.src.role == roleRow || !o.src.unit && slices.ContainsFunc(o.kids, holdsRow)
}

func holdsRows(n *node) bool {
	return n.role == roleRow || slices.ContainsFunc(n.kids, holdsRows)
}
