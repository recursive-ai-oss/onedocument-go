package presentation

import (
	"sync"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

// ResolveCache resolves surfaces and keeps what it read, so that what many
// slides inherit from one layout, master or theme is read once: the thing to
// use for a pass over a whole presentation, such as painting it.
//
// The zero value is ready to use and may be used by several goroutines at
// once. It holds no more than one entry for each surface and placeholder it
// was asked about. What it has read is not read again, so use one for one pass
// and drop it: it does not follow later changes to layouts, masters or themes.
type ResolveCache struct {
	mu       sync.Mutex
	surfaces map[*surface]*Resolution
	holders  map[*surface][]*Shape
	roots    map[*surface]*rootStyles
	lists    map[markup.Node]*drawing.ListStyle
	defaults map[*Presentation]*drawing.ListStyle
}

// rootStyles is what the surface at the end of a chain, a master as a rule,
// gives everything that inherits from it.
type rootStyles struct {
	theme        drawing.ThemeStyles
	hasTheme     bool
	masterStyles map[string]*drawing.ListStyle
}

// noStyle stands for every list style that says nothing. It is never written.
var noStyle drawing.ListStyle

// listStyle reads a list style element, without the room for one when there is
// nothing in it.
func listStyle(n markup.Node) *drawing.ListStyle {
	if n.IsZero() || n.FirstElement().IsZero() {
		return &noStyle
	}
	s := drawing.ParseListStyle(n)
	return &s
}

// Resolve reads what the surface inherits, as its Resolve method does. Asked
// again about the same surface, it returns the same Resolution.
func (c *ResolveCache) Resolve(s Surface) *Resolution {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := s.base()
	if r := c.surfaces[b]; r != nil {
		return r
	}
	if c.surfaces == nil {
		c.surfaces = map[*surface]*Resolution{}
		c.holders = map[*surface][]*Shape{}
		c.roots = map[*surface]*rootStyles{}
		c.lists = map[markup.Node]*drawing.ListStyle{}
		c.defaults = map[*Presentation]*drawing.ListStyle{}
	}
	r := c.resolve(b)
	c.surfaces[b] = r
	return r
}

func (c *ResolveCache) resolve(s *surface) *Resolution {
	r := &Resolution{chain: s.parents(), matcher: s.matcher(c.placeholders), shared: c}
	r.colors = colorMap(r.chain)
	p := s.p
	root := c.root(r.chain[len(r.chain)-1])
	r.theme, r.hasTheme, r.masterStyles = root.theme, root.hasTheme, root.masterStyles
	// Overrides apply from the farthest to the nearest.
	for i := len(r.chain) - 1; i >= 0; i-- {
		if t, err := p.theme(p.related(r.chain[i].part, relThemeOverride)); err == nil && t != nil {
			r.theme, r.hasTheme = t.Override(r.theme), true
		}
	}
	if r.defaults = c.defaults[p]; r.defaults == nil {
		r.defaults = listStyle(p.DefaultTextStyle())
		c.defaults[p] = r.defaults
	}
	list, _ := p.root(p.related(p.main, relTableStyles), nsA, "tblStyleLst")
	r.tableStyles = drawing.TableStyleList{Node: list}
	return r
}

func (c *ResolveCache) root(s *surface) *rootStyles {
	if r := c.roots[s]; r != nil {
		return r
	}
	r := &rootStyles{masterStyles: map[string]*drawing.ListStyle{}}
	switch s.kind {
	case masterSurface, notesMasterSurface, handoutMasterSurface:
		if t, err := s.p.theme(s.p.related(s.part, relTheme)); err == nil && t != nil {
			r.theme, r.hasTheme = t.Styles(), true
		}
	}
	switch s.kind {
	case masterSurface:
		styles := s.Node().Child(nsP, "txStyles")
		for _, name := range []string{"titleStyle", "bodyStyle", "otherStyle"} {
			r.masterStyles[name] = listStyle(styles.Child(nsP, name))
		}
	case notesMasterSurface:
		// The one style of the notes master serves every placeholder.
		style := listStyle(s.Node().Child(nsP, "notesStyle"))
		for _, name := range []string{"titleStyle", "bodyStyle", "otherStyle"} {
			r.masterStyles[name] = style
		}
	}
	c.roots[s] = r
	return r
}

// placeholders lists those of a layout or master.
func (c *ResolveCache) placeholders(s *surface) []*Shape {
	list, ok := c.holders[s]
	if !ok {
		list = placeholders(s)
		c.holders[s] = list
	}
	return list
}

// inheritedList reads the list style of a placeholder of a layout or master.
func (c *ResolveCache) inheritedList(body drawing.TextBody) *drawing.ListStyle {
	n := listStyleElement(body)
	if n.IsZero() {
		return &noStyle
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.lists[n]
	if s == nil {
		s = listStyle(n)
		c.lists[n] = s
	}
	return s
}
