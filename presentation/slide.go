package presentation

import (
	"iter"
	"slices"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Slide is one slide of a presentation.
type Slide struct {
	*surface
	listing markup.Node // the p:sldId, guarded by p.mu
}

// Layout is a slide layout.
type Layout struct{ *surface }

// Master is a slide master.
type Master struct{ *surface }

// Notes is the notes page of a slide.
type Notes struct{ *surface }

// NotesMaster is the master of the notes pages.
type NotesMaster struct{ *surface }

// HandoutMaster is the master of the printed handouts.
type HandoutMaster struct{ *surface }

// listSlides returns the slides in the order of p:sldIdLst, listing them on
// first use. The slice is not changed once returned.
func (p *Presentation) listSlides() []*Slide {
	p.mu.Lock()
	list := p.slides
	p.mu.Unlock()
	if list != nil {
		return list
	}
	list = []*Slide{}
	loc := diag.Location{Part: p.main.Name()}
	seen := map[*opc.Part]bool{}
	ids := map[string]bool{}
	var entries []markup.Node
	for e := range p.Node().Child(nsP, "sldIdLst").Elements() {
		if !e.Is(nsP, "sldId") {
			continue
		}
		part := p.byID(p.main, relID(e))
		if part == nil {
			p.report("pptx.slide-part-missing", diag.Dropped, loc, "a listed slide has no part: "+relID(e))
			continue
		}
		if seen[part] {
			p.report("pptx.slide-listed-twice", diag.Dropped, loc, "a slide is listed twice: "+part.Name())
			continue
		}
		seen[part] = true
		if id := attr(e, "id"); ids[id] {
			p.report("pptx.slide-id-duplicate", diag.Repaired, loc, "two slides have the id "+id)
		} else {
			ids[id] = true
		}
		if s, ok := p.surface(part, slideSurface).(*Slide); ok {
			list = append(list, s)
			entries = append(entries, e)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.slides = list
	for i, s := range list {
		p.slideOf[s.part] = s
		s.listing = entries[i]
	}
	return list
}

// relist forgets the list of slides after it has been edited.
func (p *Presentation) relist() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.slides = nil
	clear(p.slideOf)
}

// Slides iterates over the slides in the order they are shown. The iteration is
// over the slides there were when it started.
func (p *Presentation) Slides() iter.Seq[*Slide] { return slices.Values(p.listSlides()) }

// SlideCount returns the number of slides.
func (p *Presentation) SlideCount() int { return len(p.listSlides()) }

// Slide returns the slide at an index, counted from zero, or nil when there is
// none.
func (p *Presentation) Slide(i int) *Slide {
	if list := p.listSlides(); i >= 0 && i < len(list) {
		return list[i]
	}
	return nil
}

// Index returns the position of the slide, counted from zero, or -1 once it has
// been removed.
func (s *Slide) Index() int { return slices.Index(s.p.listSlides(), s) }

// entry returns the p:sldId of the slide, the zero Node once it is removed.
func (s *Slide) entry() markup.Node {
	s.p.listSlides()
	s.p.mu.Lock()
	defer s.p.mu.Unlock()
	if s.p.slideOf[s.part] != s {
		return markup.Node{}
	}
	return s.listing
}

// ID returns the slide identifier, which stays with a slide when it moves; zero
// once it has been removed.
func (s *Slide) ID() uint32 { return uint32(intAttr(s.entry(), "id", 0)) }

// Hidden reports whether the slide is left out of the show.
func (s *Slide) Hidden() bool { return !boolAttr(s.Node(), "show", true) }

// SetHidden hides the slide from the show, or shows it again.
func (s *Slide) SetHidden(hidden bool) error {
	if err := s.editable(); err != nil {
		return err
	}
	if !hidden {
		s.Node().RemoveAttr("", "show")
		return nil
	}
	return s.Node().SetAttr("", "show", "0")
}

// editable says why a slide cannot be changed.
func (s *Slide) editable() error {
	if s.p.pkg.Part(s.part.Name()) != s.part {
		return s.p.invalid("pptx.slide-removed", "the slide has been removed")
	}
	return s.Load()
}

// Layout returns the layout of the slide, or nil.
func (s *Slide) Layout() *Layout {
	part := s.p.related(s.part, relLayout)
	if part == nil {
		s.p.report("pptx.layout-missing", diag.Repaired, diag.Location{Part: s.part.Name()}, "the slide has no layout")
		return nil
	}
	l, _ := s.p.surface(part, layoutSurface).(*Layout)
	return l
}

// Title returns the text of the title placeholder of the slide, "" if it has
// none.
func (s *Slide) Title() string {
	for sh := range s.Shapes() {
		if ph, ok := sh.Placeholder(); ok && ph.role() == PlaceholderTitle {
			return sh.Text()
		}
	}
	return ""
}

// Placeholder returns the first shape of the slide that is a placeholder of the
// type. Asking for a title also finds the centred title of a title slide, and
// asking for a body also finds a content placeholder.
func (s *Slide) Placeholder(t PlaceholderType) (*Shape, bool) {
	var other *Shape
	for sh := range s.Shapes() {
		ph, ok := sh.Placeholder()
		switch {
		case !ok:
		case ph.Type == t:
			return sh, true
		case other == nil && (t == PlaceholderTitle && ph.Type == PlaceholderCenterTitle ||
			t == PlaceholderBody && ph.Type == PlaceholderObject):
			other = sh
		}
	}
	return other, other != nil
}

// SetTitle sets the text of the title placeholder, centred or not. A slide
// without one is an error matching [diag.ErrInvalid].
func (s *Slide) SetTitle(text string) error {
	sh, ok := s.Placeholder(PlaceholderTitle)
	if !ok {
		return s.p.invalid("pptx.no-title", "the slide has no title placeholder")
	}
	return sh.SetText(text)
}

// Notes returns the notes page of the slide, or nil if it has none.
func (s *Slide) Notes() *Notes {
	part := s.p.related(s.part, relNotes)
	if part == nil {
		return nil
	}
	n, _ := s.p.surface(part, notesSurface).(*Notes)
	return n
}

// Slide returns the slide the notes belong to, or nil.
func (n *Notes) Slide() *Slide {
	part := n.p.related(n.part, relSlide)
	n.p.listSlides()
	n.p.mu.Lock()
	defer n.p.mu.Unlock()
	return n.p.slideOf[part]
}

// Master returns the master of the layout, or nil.
func (l *Layout) Master() *Master {
	part := l.p.related(l.part, relMaster)
	if part == nil {
		l.p.report("pptx.master-missing", diag.Repaired, diag.Location{Part: l.part.Name()}, "the layout has no master")
		return nil
	}
	m, _ := l.p.surface(part, masterSurface).(*Master)
	return m
}

// Type returns the layout type, such as "title" or "obj", "cust" when the
// layout does not say (ECMA-376 Part 1, 19.7.15).
func (l *Layout) Type() string {
	if t := attr(l.Node(), "type"); t != "" {
		return t
	}
	return "cust"
}

// listed returns the parts a list of r:id entries names.
func (p *Presentation) listed(owner *opc.Part, list markup.Node, code, what string) []*opc.Part {
	var parts []*opc.Part
	for e := range list.Elements() {
		if id := relID(e); id != "" {
			if part := p.byID(owner, id); part != nil {
				if !slices.Contains(parts, part) {
					parts = append(parts, part)
				}
			} else {
				p.report(code, diag.Dropped, diag.Location{Part: owner.Name()}, "a listed "+what+" has no part: "+id)
			}
		}
	}
	return parts
}

// Masters iterates over the slide masters.
func (p *Presentation) Masters() iter.Seq[*Master] {
	return func(yield func(*Master) bool) {
		for _, part := range p.listed(p.main, p.Node().Child(nsP, "sldMasterIdLst"), "pptx.master-missing", "master") {
			if m, ok := p.surface(part, masterSurface).(*Master); ok && !yield(m) {
				return
			}
		}
	}
}

// Layouts iterates over the layouts of the master.
func (m *Master) Layouts() iter.Seq[*Layout] {
	return func(yield func(*Layout) bool) {
		for _, part := range m.p.listed(m.part, m.Node().Child(nsP, "sldLayoutIdLst"), "pptx.layout-missing", "layout") {
			if l, ok := m.p.surface(part, layoutSurface).(*Layout); ok && !yield(l) {
				return
			}
		}
	}
}

// Layout returns the first layout, over the masters in order, with the given
// name, or nil.
func (p *Presentation) Layout(name string) *Layout {
	for m := range p.Masters() {
		for l := range m.Layouts() {
			if l.Name() == name {
				return l
			}
		}
	}
	return nil
}

// ThemePart returns the theme part of the master, or nil.
func (m *Master) ThemePart() *opc.Part { return m.p.related(m.part, relTheme) }

// ThemePart returns the theme part of the notes master, or nil.
func (m *NotesMaster) ThemePart() *opc.Part { return m.p.related(m.part, relTheme) }

// ThemePart returns the theme part of the handout master, or nil.
func (m *HandoutMaster) ThemePart() *opc.Part { return m.p.related(m.part, relTheme) }

// NotesMaster returns the notes master, or nil.
func (p *Presentation) NotesMaster() *NotesMaster {
	part := p.related(p.main, relNotesMaster)
	if part == nil {
		return nil
	}
	m, _ := p.surface(part, notesMasterSurface).(*NotesMaster)
	return m
}

// HandoutMaster returns the handout master, or nil.
func (p *Presentation) HandoutMaster() *HandoutMaster {
	part := p.related(p.main, relHandoutMaster)
	if part == nil {
		return nil
	}
	m, _ := p.surface(part, handoutMasterSurface).(*HandoutMaster)
	return m
}
