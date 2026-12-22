// Package schema holds what the typed views of the Office Open XML schemas share,
// and describes those schemas as data.
//
// The views live in one package per group of namespaces: [wml], [sml], [pml],
// [dml] and so on. A view is a struct with one field, the [markup.Node] it
// reads and writes, so a node of any tree becomes a view with a composite
// literal and a view gives back its node with no conversion:
//
//	p := wml.P{Node: node}
//	if jc, ok := p.PPr().Jc().Val(); ok { … }
//	r, err := p.AddR()
//
// The zero view is safe: getters return zero values and setters an error.
//
// Attribute getters return the value and whether the attribute is there and well
// formed; when it is absent and the schema declares a default, they return the
// default and false. Setters keep the position of an attribute already there.
//
// A child getter returns the first child of its name, or a zero view. It looks
// at direct children only: content inside mc:AlternateContent is reached
// through [markup.Consumer]. Ensure methods return the child, inserting it
// where the schema puts it when it is missing; Add methods insert another after
// those already there; Each methods iterate over them. Insertion never moves or
// removes anything, unknown markup included, and fails rather than add a second
// alternative of a choice. A new element is empty: attributes and children that
// the schema requires are for the caller to set. Extension elements written
// outside an extension list may need mc:Ignorable for other consumers, which is
// also left to the caller.
//
// Strict documents are read and edited like Transitional ones.
//
// The views are generated from the schemas of ECMA-376, 5th edition, and the
// Microsoft extension schemas published in the Open Specifications.
//
// [wml]: https://pkg.go.dev/recursiveai.org/go/onedocument/schema/wml
// [sml]: https://pkg.go.dev/recursiveai.org/go/onedocument/schema/sml
// [pml]: https://pkg.go.dev/recursiveai.org/go/onedocument/schema/pml
// [dml]: https://pkg.go.dev/recursiveai.org/go/onedocument/schema/dml
package schema

import (
	"slices"
	"sync"

	"recursiveai.org/go/onedocument/markup"
)

// Type describes a complex type of a schema: the attributes and children an
// element of the type may have. A Type must not be modified.
type Type struct {
	// Name is the namespace of the type and its name in the schema. A type the
	// schema leaves anonymous is named after its parent and element.
	Name markup.Name
	// View is the name of the Go view type.
	View string
	// Attributes lists the attributes in schema order.
	Attributes []Attribute
	// Children lists the child elements in schema order.
	Children []Element
	// Text is the simple type of the character content, "" if the type has
	// element content or none.
	Text string
	// AnyElement and AnyAttribute report that the schema also admits content
	// it does not name.
	AnyElement, AnyAttribute bool
}

// Attribute describes an attribute. The namespace of an unqualified attribute
// is "".
type Attribute struct {
	Space, Local string
	// Type is the simple type, such as "w:ST_Jc" or "xsd:int".
	Type     string
	Required bool
	// Default is the value the schema gives an absent attribute, when
	// HasDefault says it gives one. The typed getter returns it, with false.
	Default    string
	HasDefault bool
}

// Element describes a child element.
type Element struct {
	// Space is the Transitional namespace of the element.
	Space, Local string
	// TypeSpace and TypeName name the complex type, or the simple type, of the
	// element. Both are "" where no pinned schema declares it.
	TypeSpace, TypeName string
	// Rank is the position among the children: a child comes after every child
	// of lower rank. Children that may be mixed freely share a rank, except
	// in run and font properties, which take the order the schema lists.
	Rank uint16
	// Choice is non-zero for a child that is one alternative of a choice made
	// once: two children with the same Choice and different Alternative
	// exclude each other.
	Choice, Alternative uint8
	// Many reports that the child may occur more than once.
	Many bool
}

// Root is an element that a schema declares globally.
type Root struct {
	Name, Type markup.Name
}

// Set is the types and global elements of one view package. A Set must not be
// modified.
type Set struct {
	// Types lists the complex types.
	Types []*Type
	// Roots lists the globally declared elements.
	Roots []Root

	once  sync.Once
	types map[markup.Name]*Type
	roots map[markup.Name]markup.Name
}

func (s *Set) index() {
	s.once.Do(func() {
		s.types = make(map[markup.Name]*Type, len(s.Types))
		for _, t := range s.Types {
			s.types[t.Name] = t
		}
		s.roots = make(map[markup.Name]markup.Name, len(s.Roots))
		for _, r := range s.Roots {
			s.roots[r.Name] = r.Type
		}
	})
}

// Type returns the complex type of that name, or nil.
func (s *Set) Type(name markup.Name) *Type {
	s.index()
	return s.types[name]
}

// Root returns the complex type of a globally declared element, or nil if there
// is none in this set. A Strict namespace matches its Transitional equivalent.
func (s *Set) Root(element markup.Name) *Type {
	s.index()
	element.Space = markup.Canonical(element.Space)
	name, ok := s.roots[element]
	if !ok {
		return nil
	}
	return s.types[name]
}

// Child returns the description of the child element with that name, or nil.
func (t *Type) Child(space, local string) *Element {
	space = markup.Canonical(space)
	i := slices.IndexFunc(t.Children, func(e Element) bool { return e.Local == local && e.Space == space })
	if i < 0 {
		return nil
	}
	return &t.Children[i]
}

// Attribute returns the description of the attribute with that name, or nil.
func (t *Type) Attribute(space, local string) *Attribute {
	space = markup.Canonical(space)
	i := slices.IndexFunc(t.Attributes, func(a Attribute) bool { return a.Local == local && a.Space == space })
	if i < 0 {
		return nil
	}
	return &t.Attributes[i]
}
