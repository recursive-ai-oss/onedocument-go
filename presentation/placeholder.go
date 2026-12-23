package presentation

import (
	"slices"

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

// matchIndex finds the layout placeholder a slide placeholder stands on: by
// index when it has one, preferring a compatible type among those that share
// it, and by role otherwise.
func matchIndex(list []*Shape, ph Placeholder) *Shape {
	if ph.Index == 0 {
		return matchRole(list, ph)
	}
	var first *Shape
	for _, c := range list {
		if other, _ := c.Placeholder(); other.Index == ph.Index {
			if other.role() == ph.role() {
				return c
			}
			if first == nil {
				first = c
			}
		}
	}
	return first
}

// matchRole finds the placeholder of the same type, or failing that of the same
// role.
func matchRole(list []*Shape, ph Placeholder) *Shape {
	var byRole *Shape
	for _, c := range list {
		other, _ := c.Placeholder()
		if other.Type == ph.Type && other.Index == ph.Index {
			return c
		}
		if other.role() == ph.role() && (byRole == nil || preferred(other, byRole)) {
			byRole = c
		}
	}
	return byRole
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
	return s.surface.matcher(placeholders).chain(s)
}

// matcher holds the placeholders that those of a surface can stand on.
type matcher struct {
	notes          bool
	layout, master []*Shape // master is the notes master for a notes page
}

func (s *surface) matcher(placeholders func(*surface) []*Shape) matcher {
	var m matcher
	switch self := s.self.(type) {
	case *Slide:
		if l := self.Layout(); l != nil {
			m.layout = placeholders(l.surface)
			if master := l.Master(); master != nil {
				m.master = placeholders(master.surface)
			}
		}
	case *Layout:
		if master := self.Master(); master != nil {
			m.master = placeholders(master.surface)
		}
	case *Notes:
		m.notes = true
		if master := s.p.NotesMaster(); master != nil {
			m.master = placeholders(master.surface)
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
		i := slices.IndexFunc(m.master, func(c *Shape) bool {
			other, _ := c.Placeholder()
			return other.Type == ph.Type && other.Index == ph.Index
		})
		if i >= 0 {
			return append(chain, m.master[i])
		}
		if c := matchRole(m.master, ph); c != nil {
			chain = append(chain, c)
		}
		return chain
	}
	if c := matchIndex(m.layout, ph); c != nil {
		chain = append(chain, c)
		ph, _ = c.Placeholder()
	}
	if c := matchRole(m.master, Placeholder{Type: ph.role()}); c != nil {
		chain = append(chain, c)
	}
	return chain
}
