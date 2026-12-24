package odf

import (
	"iter"

	"recursiveai.org/go/onedocument/markup"
)

// The families of [StyleSet] that are not values of style:family.
const (
	ListFamily       = "list"        // text:list-style
	PageLayoutFamily = "page-layout" // style:page-layout
	MasterPageFamily = "master-page" // style:master-page
)

// Style is one style of a document.
type Style struct {
	// Family is the value of style:family, or one of the family constants.
	Family, Name string
	// DisplayName is style:display-name, else Name.
	DisplayName string
	// Parent is style:parent-style-name, "" when there is none.
	Parent string
	// Automatic reports a style of office:automatic-styles, which holds
	// direct formatting.
	Automatic bool
	// Node is the element that defines the style.
	Node markup.Node
}

type styleKey struct{ family, name string }

// StyleSet is the styles of a document as they were when it was asked for.
type StyleSet struct {
	common   map[styleKey]*Style
	order    []*Style
	defaults map[string]markup.Node
	// The automatic styles of content.xml and of styles.xml, which have
	// names of their own (Part 3, 3.15.3).
	body, master map[styleKey]*Style
	outline      markup.Node
}

// Styles returns the styles of the document.
func (p *Package) Styles() (*StyleSet, error) {
	s := &StyleSet{common: map[styleKey]*Style{}, defaults: map[string]markup.Node{}, body: map[styleKey]*Style{}, master: map[styleKey]*Style{}}
	if p.flat != nil {
		s.read(p.flat, s.body)
		s.master = s.body
		return s, nil
	}
	for _, part := range []struct {
		name string
		into map[styleKey]*Style
	}{{StylesPart, s.master}, {ContentPart, s.body}} {
		if !p.Has(part.name) {
			continue
		}
		doc, err := p.XML(part.name)
		if err != nil {
			return nil, err
		}
		s.read(doc, part.into)
	}
	return s, nil
}

func (s *StyleSet) read(doc *markup.Document, automatic map[styleKey]*Style) {
	for section := range doc.Root().Elements() {
		if section.NamespaceURI() != NSOffice {
			continue
		}
		auto := false
		switch section.LocalName() {
		case "styles", "master-styles":
		case "automatic-styles":
			auto = true
		default:
			continue
		}
		for n := range section.Elements() {
			family := ""
			switch {
			case n.Is(NSStyle, "style"):
				family, _ = n.Attr(NSStyle, "family")
			case n.Is(NSStyle, "default-style"):
				if f, ok := n.Attr(NSStyle, "family"); ok {
					s.defaults[f] = n
				}
				continue
			case n.Is(NSText, "list-style"):
				family = ListFamily
			case n.Is(NSText, "outline-style"):
				s.outline = n
				continue
			case n.Is(NSStyle, "page-layout"):
				family = PageLayoutFamily
			case n.Is(NSStyle, "master-page"):
				family = MasterPageFamily
			default:
				continue
			}
			st := &Style{Family: family, Automatic: auto, Node: n}
			st.Name, _ = n.Attr(NSStyle, "name")
			st.Parent, _ = n.Attr(NSStyle, "parent-style-name")
			if st.DisplayName, _ = n.Attr(NSStyle, "display-name"); st.DisplayName == "" {
				st.DisplayName = st.Name
			}
			key := styleKey{family, st.Name}
			into := s.common
			if auto {
				into = automatic
			}
			if into[key] == nil {
				into[key] = st
				s.order = append(s.order, st)
			}
		}
	}
}

// All iterates over the named styles, those of office:styles and the master
// pages, in their order.
func (s *StyleSet) All() iter.Seq[Style] {
	return func(yield func(Style) bool) {
		for _, st := range s.order {
			if !st.Automatic && !yield(*st) {
				return
			}
		}
	}
}

// Find returns the style that content of the body means by the name: an
// automatic style of content.xml, else a named style.
func (s *StyleSet) Find(family, name string) (Style, bool) { return s.find(s.body, family, name) }

// FindMaster is [StyleSet.Find] for the content of headers and footers and for
// page layouts, whose automatic styles are those of styles.xml.
func (s *StyleSet) FindMaster(family, name string) (Style, bool) {
	return s.find(s.master, family, name)
}

func (s *StyleSet) find(auto map[styleKey]*Style, family, name string) (Style, bool) {
	key := styleKey{family, name}
	st := auto[key]
	if st == nil {
		st = s.common[key]
	}
	if st == nil {
		return Style{}, false
	}
	return *st, true
}

// Default returns the style:default-style of a family.
func (s *StyleSet) Default(family string) (markup.Node, bool) {
	n, ok := s.defaults[family]
	return n, ok
}

// Outline returns text:outline-style, which numbers headings.
func (s *StyleSet) Outline() (markup.Node, bool) { return s.outline, !s.outline.IsZero() }

const maxChain = 64

// Chain returns a style followed by its ancestors, nearest first. A loop of
// parents ends where it closes, which loop reports; at most 64 styles are
// followed.
func (s *StyleSet) Chain(st Style) (chain []Style, loop bool) {
	// Every style of a file may be asked for its chain, so a loop is looked for
	// in the chain itself: a chain is short, and a set of its own for each
	// would cost more than the walk.
	chain = make([]Style, 0, 4)
	for {
		chain = append(chain, st)
		parent := s.common[styleKey{st.Family, st.Parent}]
		if st.Parent == "" || parent == nil || len(chain) == maxChain {
			return chain, false
		}
		for i := range chain {
			if chain[i].Node == parent.Node {
				return chain, true
			}
		}
		st = *parent
	}
}

// Property returns the value of a property of a style as written: the nearest
// along the chain of parents, then that of the family's default style. element
// is a properties element of the style namespace, such as "text-properties".
func (s *StyleSet) Property(st Style, element, space, local string) (string, bool) {
	chain, _ := s.Chain(st)
	for _, c := range chain {
		if v, ok := c.Node.Child(NSStyle, element).Attr(space, local); ok {
			return v, true
		}
	}
	if d, ok := s.defaults[st.Family]; ok {
		return d.Child(NSStyle, element).Attr(space, local)
	}
	return "", false
}
