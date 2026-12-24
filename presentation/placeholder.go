package presentation

import (
	"recursiveai.org/go/onedocument/markup"
)

// PlaceholderType is the type of a placeholder (ECMA-376 Part 1, 19.7.10).
type PlaceholderType string

// The placeholder types.
const (
	PlaceholderTitle       PlaceholderType = "title"
	PlaceholderCenterTitle PlaceholderType = "ctrTitle"
	PlaceholderSubtitle    PlaceholderType = "subTitle"
	PlaceholderBody        PlaceholderType = "body"
	PlaceholderObject      PlaceholderType = "obj"
	PlaceholderChart       PlaceholderType = "chart"
	PlaceholderTable       PlaceholderType = "tbl"
	PlaceholderClipArt     PlaceholderType = "clipArt"
	PlaceholderDiagram     PlaceholderType = "dgm"
	PlaceholderMedia       PlaceholderType = "media"
	PlaceholderPicture     PlaceholderType = "pic"
	PlaceholderDate        PlaceholderType = "dt"
	PlaceholderFooter      PlaceholderType = "ftr"
	PlaceholderHeader      PlaceholderType = "hdr"
	PlaceholderSlideNumber PlaceholderType = "sldNum"
	PlaceholderSlideImage  PlaceholderType = "sldImg"
)

// Placeholder is the p:ph of a shape.
type Placeholder struct {
	// Type is "obj" when the file does not give one.
	Type  PlaceholderType
	Index uint32
	// Size is "full", "half" or "quarter" and Orientation "horz" or "vert",
	// each "" when the file does not give it.
	Size, Orientation string
}

// role is the placeholder of a master that a placeholder of this type stands
// on: the centred title is a title, and every kind of content is body.
func (ph Placeholder) role() PlaceholderType {
	switch ph.Type {
	case PlaceholderTitle, PlaceholderCenterTitle:
		return PlaceholderTitle
	case PlaceholderDate, PlaceholderFooter, PlaceholderHeader, PlaceholderSlideNumber, PlaceholderSlideImage:
		return ph.Type
	}
	return PlaceholderBody
}

func (s *Shape) ph() markup.Node { return s.nonVisual().Child(nsP, "nvPr").Child(nsP, "ph") }

// Placeholder returns what placeholder the shape is, if it is one.
func (s *Shape) Placeholder() (Placeholder, bool) {
	n := s.ph()
	if n.IsZero() {
		return Placeholder{}, false
	}
	ph := Placeholder{Type: PlaceholderType(attr(n, "type")), Index: uint32(intAttr(n, "idx", 0)),
		Size: attr(n, "sz"), Orientation: attr(n, "orient")}
	if ph.Type == "" {
		ph.Type = PlaceholderObject
	}
	return ph, true
}

// placeholders returns the placeholder shapes of a surface, groups included.
func placeholders(s *surface) []*Shape {
	var list []*Shape
	for sh := range s.AllShapes() {
		if !sh.ph().IsZero() {
			list = append(list, sh)
		}
	}
	return list
}

// holderSet is the placeholders of a surface, arranged so that finding the one
// a shape stands on does not read them all again for every shape.
type holderSet struct {
	list []*Shape
	// The first with a type and index, the preferred one of a role, and the
	// first of an index, of any role and of each.
	exact           map[holderKey]*Shape
	roles           map[PlaceholderType]*Shape
	first           map[uint32]*Shape
	indexRole       map[holderKey]*Shape
	document        *markup.Document
	documentVersion uint64
}

type holderKey struct {
	kind  PlaceholderType
	index uint32
}

func arrange(list []*Shape) *holderSet {
	h := &holderSet{list: list, exact: map[holderKey]*Shape{}, roles: map[PlaceholderType]*Shape{},
		first: map[uint32]*Shape{}, indexRole: map[holderKey]*Shape{}}
	for _, c := range list {
		ph, _ := c.Placeholder()
		if k := (holderKey{ph.Type, ph.Index}); h.exact[k] == nil {
			h.exact[k] = c
		}
		if chosen := h.roles[ph.role()]; chosen == nil || preferred(ph, chosen) {
			h.roles[ph.role()] = c
		}
		if h.first[ph.Index] == nil {
			h.first[ph.Index] = c
		}
		if k := (holderKey{ph.role(), ph.Index}); h.indexRole[k] == nil {
			h.indexRole[k] = c
		}
	}
	return h
}

// holders is the placeholders of the surface as its part stands now.
func (s *surface) holders() *holderSet {
	doc := s.Node().Document()
	var version uint64
	if doc != nil {
		version = doc.Version()
	}
	if h := s.held.Load(); h != nil && h.document == doc && h.documentVersion == version {
		return h
	}
	h := arrange(placeholders(s))
	h.document, h.documentVersion = doc, version
	s.held.Store(h)
	return h
}

// matchIndex finds the layout placeholder a slide placeholder stands on: by
// index when it has one, preferring a compatible type among those that share
// it, and by role otherwise.
func (h *holderSet) matchIndex(ph Placeholder) *Shape {
	if h == nil {
		return nil
	}
	if ph.Index == 0 {
		return h.matchRole(ph)
	}
	if c := h.indexRole[holderKey{ph.role(), ph.Index}]; c != nil {
		return c
	}
	return h.first[ph.Index]
}

// matchRole finds the placeholder of the same type, or failing that of the same
// role.
func (h *holderSet) matchRole(ph Placeholder) *Shape {
	if h == nil {
		return nil
	}
	if c := h.exact[holderKey{ph.Type, ph.Index}]; c != nil {
		return c
	}
	return h.roles[ph.role()]
}

// preferred reports whether a is a better stand for its role than the shape
// already chosen: the placeholder of the role's own type, without an index.
func preferred(a Placeholder, chosen *Shape) bool {
	b, _ := chosen.Placeholder()
	return a.Type == a.role() && (b.Type != b.role() || a.Index == 0 && b.Index != 0)
}

// Parent returns the placeholder the shape inherits from directly: on the
// layout for a slide, on the master for a layout, on the notes master for a
// notes page. It is nil when the shape is not a placeholder or nothing matches.
func (s *Shape) Parent() *Shape {
	if c := s.Chain(); len(c) > 1 {
		return c[1]
	}
	return nil
}

// Chain returns the shape followed by the placeholders it inherits from, the
// nearest first: what position and properties are resolved over. For a shape
// that is not a placeholder it is the shape alone.
func (s *Shape) Chain() []*Shape {
	if s.ph().IsZero() {
		return []*Shape{s}
	}
	return s.surface.matcher((*surface).holders).chain(s)
}

// matcher holds the placeholders that those of a surface can stand on.
type matcher struct {
	notes          bool
	layout, master *holderSet // master is the notes master for a notes page
}

func (s *surface) matcher(holders func(*surface) *holderSet) matcher {
	var m matcher
	switch self := s.self.(type) {
	case *Slide:
		if l := self.Layout(); l != nil {
			m.layout = holders(l.surface)
			if master := l.Master(); master != nil {
				m.master = holders(master.surface)
			}
		}
	case *Layout:
		if master := self.Master(); master != nil {
			m.master = holders(master.surface)
		}
	case *Notes:
		m.notes = true
		if master := s.p.NotesMaster(); master != nil {
			m.master = holders(master.surface)
		}
	}
	return m
}

func (m matcher) chain(s *Shape) []*Shape {
	chain := []*Shape{s}
	ph, ok := s.Placeholder()
	if !ok {
		return chain
	}
	if m.notes {
		if c := m.master.matchRole(ph); c != nil {
			chain = append(chain, c)
		}
		return chain
	}
	if c := m.layout.matchIndex(ph); c != nil {
		chain = append(chain, c)
		ph, _ = c.Placeholder()
	}
	if c := m.master.matchRole(Placeholder{Type: ph.role()}); c != nil {
		chain = append(chain, c)
	}
	return chain
}
