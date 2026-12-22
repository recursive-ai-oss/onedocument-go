package presentation

import (
	"iter"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

// Link is where a hyperlink or action leads.
type Link struct {
	// URL is the target outside the presentation. It is never fetched.
	URL string
	// Slide is the slide of this presentation the link jumps to.
	Slide *Slide
	// Action is the action as written, such as
	// "ppaction://hlinkshowjump?jump=nextslide" (ECMA-376 Part 1, 21.1.2.3.5).
	Action  string
	Tooltip string
}

const slideJump = "ppaction://hlinksldjump"

// ResolveLink reads an a:hlinkClick or a:hlinkHover element of a surface of the
// presentation, of a shape or of a run of text.
func (p *Presentation) ResolveLink(on Surface, n markup.Node) Link {
	l := Link{Action: attr(n, "action"), Tooltip: attr(n, "tooltip")}
	rels, err := on.Part().Relationships()
	if err != nil {
		return l
	}
	rel, ok := rels.ByID(relID(n))
	if !ok {
		return l
	}
	if rel.External {
		l.URL = rel.Target
		return l
	}
	if part := rels.Part(rel); part != nil {
		p.listSlides()
		p.mu.Lock()
		l.Slide = p.slideOf[part]
		p.mu.Unlock()
	}
	return l
}

// Link returns where a click on the shape leads.
func (s *Shape) Link() (Link, bool) {
	n := s.cNvPr().Child(nsA, "hlinkClick")
	if n.IsZero() {
		return Link{}, false
	}
	return s.surface.p.ResolveLink(s.Surface(), n), true
}

// SetLink makes a click on the shape lead to a URL or to a slide of the
// presentation, or perform an action; the zero Link removes what there was.
func (s *Shape) SetLink(l Link) error {
	p := s.surface.p
	if err := s.surface.writable(); err != nil {
		return err
	}
	nv := s.cNvPr()
	if nv.IsZero() {
		return p.invalid("pptx.no-properties", "the shape has no p:cNvPr")
	}
	old := nv.Child(nsA, "hlinkClick")
	ids := relationshipIDs(old)
	var x string
	if l != (Link{}) {
		h, err := s.surface.linkTo(l)
		if err != nil {
			return err
		}
		x = `<a:hlinkClick r:id="` + markup.Escape(h.ID) + `"`
		if h.Action != "" {
			x += ` action="` + markup.Escape(h.Action) + `"`
		}
		if h.Tooltip != "" {
			x += ` tooltip="` + markup.Escape(h.Tooltip) + `"`
		}
	}
	if !old.IsZero() {
		if err := old.Remove(); err != nil {
			return err
		}
	}
	if x != "" {
		// a:hlinkClick comes first in CT_NonVisualDrawingProps.
		if _, err := nv.PrependXML(p.qualify(nv, x+"/>")); err != nil {
			return err
		}
	}
	return s.surface.release(ids)
}

// SetRunLink makes a click on a run of the shape's text, or of a cell of its
// table, lead where l says; the zero Link removes what there was.
func (s *Shape) SetRunLink(run drawing.TextRun, l Link) error {
	p := s.surface.p
	if err := s.surface.writable(); err != nil {
		return err
	}
	inside := false
	for n := run.Node; !n.IsZero(); n = n.Parent() {
		inside = inside || n == s.node
	}
	if !inside {
		return p.invalid("pptx.run", "the run is not one of the shape")
	}
	props := run.Properties()
	ids := relationshipIDs(run.Node.Child(nsA, "rPr").Child(nsA, "hlinkClick"))
	props.Link = drawing.Opt[drawing.Hyperlink]{}
	if l != (Link{}) {
		h, err := s.surface.linkTo(l)
		if err != nil {
			return err
		}
		props.Link = drawing.Some(h)
	}
	if err := run.SetProperties(props); err != nil {
		return err
	}
	return s.surface.release(ids)
}

// linkTo checks a link and adds the relationship it needs.
func (s *surface) linkTo(l Link) (drawing.Hyperlink, error) {
	p := s.p
	h := drawing.Hyperlink{Action: l.Action, Tooltip: l.Tooltip}
	if l.URL != "" && l.Slide != nil {
		return h, p.invalid("pptx.link-target", "a link leads to a URL or to a slide")
	}
	if l.Slide != nil {
		if err := p.own(l.Slide); err != nil {
			return h, err
		}
		if l.Slide.part == s.part {
			return h, p.invalid("pptx.link-target", "a slide cannot link to itself")
		}
	}
	rels, err := s.part.Relationships()
	if err != nil {
		return h, err
	}
	switch {
	case l.URL != "":
		h.ID = rels.AddExternal(p.relType(relHyperlink), l.URL).ID
	case l.Slide != nil:
		h.ID = rels.Add(p.relType(relSlide), l.Slide.part).ID
		if h.Action == "" {
			h.Action = slideJump
		}
	}
	return h, nil
}

// referenced reports whether an attribute of the relationships namespace names
// the id.
func referenced(root markup.Node, id string) bool {
	for n := range root.Descendants() {
		for a := range n.Attrs() {
			if a.Name.Space == nsR && a.Value == id {
				return true
			}
		}
	}
	return false
}

// Hyperlink is a link found on a surface.
type Hyperlink struct {
	Shape *Shape
	// Text is the text of the run the link is on, "" for a link of the whole
	// shape.
	Text string
	// Hover is set for a link followed when the pointer passes over it.
	Hover bool
	Link
}

// Hyperlinks iterates over the links of the shapes and of their text.
func (s *surface) Hyperlinks() iter.Seq[Hyperlink] {
	return func(yield func(Hyperlink) bool) {
		for sh := range s.AllShapes() {
			if sh.Kind() == KindGroup {
				for _, n := range []markup.Node{sh.cNvPr().Child(nsA, "hlinkClick"), sh.cNvPr().Child(nsA, "hlinkHover")} {
					if !n.IsZero() && !yield(Hyperlink{Shape: sh, Hover: n.LocalName() == "hlinkHover", Link: s.p.ResolveLink(s.self, n)}) {
						return
					}
				}
				continue
			}
			for n := range sh.node.Descendants() {
				hover := n.Is(nsA, "hlinkHover") || n.Is(nsA, "hlinkMouseOver")
				if !hover && !n.Is(nsA, "hlinkClick") {
					continue
				}
				var text strings.Builder
				if run := n.Parent().Parent(); run.Is(nsA, "r") || run.Is(nsA, "fld") {
					text.WriteString(run.Child(nsA, "t").Text())
				}
				if !yield(Hyperlink{Shape: sh, Text: text.String(), Hover: hover, Link: s.p.ResolveLink(s.self, n)}) {
					return
				}
			}
		}
	}
}
