package presentation

import (
	"crypto/sha256"
	"fmt"
	"iter"
	"slices"

	"recursiveai.org/go/onedocument/markup"
)

// The extension of p:presentation that holds the sections ([MS-PPTX] 2.3).
const sectionExtension = "{521415D9-36F7-43E2-AB2F-B90AF26B5E84}"

// Section is a named run of slides.
type Section struct {
	p    *Presentation
	node markup.Node
}

// Node returns the p14:section element.
func (s *Section) Node() markup.Node { return s.node }

// Name returns the name of the section.
func (s *Section) Name() string { return attr(s.node, "name") }

// ID returns the GUID that names the section.
func (s *Section) ID() string { return attr(s.node, "id") }

// SetName renames the section.
func (s *Section) SetName(name string) error { return s.node.SetAttr("", "name", name) }

// Slides returns the slides of the section.
func (s *Section) Slides() []*Slide {
	byID := map[string]*Slide{}
	for _, sl := range s.p.listSlides() {
		byID[attr(sl.entry(), "id")] = sl
	}
	var out []*Slide
	for e := range s.node.Child(nsP14, "sldIdLst").Elements() {
		if sl := byID[attr(e, "id")]; sl != nil {
			out = append(out, sl)
		}
	}
	return out
}

func (p *Presentation) sectionList() markup.Node {
	for ext := range p.Node().Child(nsP, "extLst").Elements() {
		if l := ext.Child(nsP14, "sectionLst"); !l.IsZero() {
			return l
		}
	}
	return markup.Node{}
}

func (p *Presentation) sections() []*Section {
	var out []*Section
	for e := range p.sectionList().Elements() {
		if e.Is(nsP14, "section") {
			out = append(out, &Section{p, e})
		}
	}
	return out
}

// Sections iterates over the sections in order.
func (p *Presentation) Sections() iter.Seq[*Section] { return slices.Values(p.sections()) }

// Section returns the section the slide is in, or nil.
func (s *Slide) Section() *Section {
	id := attr(s.entry(), "id")
	for _, sec := range s.p.sections() {
		if !sec.entry(id).IsZero() {
			return sec
		}
	}
	return nil
}

func (s *Section) entry(id string) markup.Node {
	for e := range s.node.Child(nsP14, "sldIdLst").Elements() {
		if attr(e, "id") == id {
			return e
		}
	}
	return markup.Node{}
}

// members returns the p14:sldIdLst of the section, adding it if need be.
func (s *Section) members() (markup.Node, error) {
	if l := s.node.Child(nsP14, "sldIdLst"); !l.IsZero() {
		return l, nil
	}
	return s.node.PrependXML(`<p14:sldIdLst xmlns:p14="` + nsP14 + `"/>`)
}

func sectionEntry(id string) string {
	return `<p14:sldId xmlns:p14="` + nsP14 + `" id="` + markup.Escape(id) + `"/>`
}

func (p *Presentation) dropFromSections(id string) error {
	for _, sec := range p.sections() {
		if e := sec.entry(id); !e.IsZero() {
			if err := e.Remove(); err != nil {
				return err
			}
		}
	}
	return nil
}

// placeInSection puts a slide that was added or moved into the section of the
// slide before it, or at the start of the first section.
func (p *Presentation) placeInSection(s *Slide) error {
	sections := p.sections()
	if len(sections) == 0 {
		return nil
	}
	id := attr(s.entry(), "id")
	if err := p.dropFromSections(id); err != nil {
		return err
	}
	if i := s.Index(); i > 0 {
		prev := attr(p.Slide(i-1).entry(), "id")
		for _, sec := range sections {
			if e := sec.entry(prev); !e.IsZero() {
				_, err := e.InsertXMLAfter(sectionEntry(id))
				return err
			}
		}
	}
	list, err := sections[0].members()
	if err != nil {
		return err
	}
	_, err = list.PrependXML(sectionEntry(id))
	return err
}

// guid makes a GUID from what it names, so that the same edits give the same
// bytes.
func guid(seed ...any) string {
	h := sha256.Sum256([]byte(fmt.Sprint(seed...)))
	h[6], h[8] = h[6]&0x0f|0x40, h[8]&0x3f|0x80
	return fmt.Sprintf("{%X-%X-%X-%X-%X}", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

func (p *Presentation) sectionXML(name string, n int, slides []*Slide) string {
	s := `<p14:section xmlns:p14="` + nsP14 + `" name="` + markup.Escape(name) + `" id="` + guid("section", n, name) + `"><p14:sldIdLst>`
	for _, sl := range slides {
		s += `<p14:sldId id="` + attr(sl.entry(), "id") + `"/>`
	}
	return s + "</p14:sldIdLst></p14:section>"
}

// AddSection starts a section at a slide: the slide and those after it in the
// same section move to the new one. With a nil slide the section is added empty
// at the end. Every slide of a presentation with sections is in one, so the
// first section added also gathers the slides before it into a section named
// "Default Section".
func (p *Presentation) AddSection(name string, first *Slide) (*Section, error) {
	slides := p.listSlides()
	at := len(slides)
	if first != nil {
		if err := p.own(first); err != nil {
			return nil, err
		}
		at = first.Index()
	}
	list := p.sectionList()
	if list.IsZero() {
		ext, err := p.ensureChild(p.Node(), nsP, "p", "extLst", presentationOrder)
		if err != nil {
			return nil, err
		}
		n, err := p.appendTo(ext, `<p:ext uri="`+sectionExtension+`"><p14:sectionLst xmlns:p14="`+nsP14+`"/></p:ext>`)
		if err != nil {
			return nil, err
		}
		list = n.FirstElement()
		if at > 0 {
			if _, err := list.AppendXML(p.sectionXML("Default Section", 0, slides[:at])); err != nil {
				return nil, err
			}
		}
		n, err = list.AppendXML(p.sectionXML(name, 1, slides[at:]))
		if err != nil {
			return nil, err
		}
		return &Section{p, n}, nil
	}
	sections := p.sections()
	var moved []*Slide
	var after *Section
	if first != nil {
		if after = first.Section(); after != nil {
			members := after.Slides()
			moved = members[slices.Index(members, first):]
		} else {
			moved = []*Slide{first}
		}
	}
	fragment := p.sectionXML(name, len(sections), moved)
	for _, sl := range moved {
		if err := p.dropFromSections(attr(sl.entry(), "id")); err != nil {
			return nil, err
		}
	}
	var n markup.Node
	var err error
	if after != nil {
		n, err = after.node.InsertXMLAfter(fragment)
	} else {
		n, err = list.AppendXML(fragment)
	}
	if err != nil {
		return nil, err
	}
	return &Section{p, n}, nil
}

// RemoveSection removes a section and keeps its slides, which join the section
// before it, or the one after it for the first. Removing the only section
// leaves the presentation without sections.
func (p *Presentation) RemoveSection(s *Section) error {
	if s == nil || s.p != p || s.node.Parent() != p.sectionList() || p.sectionList().IsZero() {
		return p.invalid("pptx.section-not-found", "the section is not one of this presentation")
	}
	sections := p.sections()
	if len(sections) == 1 {
		// The list sits alone in its p:ext.
		ext := s.node.Parent().Parent()
		extLst := ext.Parent()
		if err := ext.Remove(); err != nil {
			return err
		}
		if extLst.FirstElement().IsZero() {
			return extLst.Remove()
		}
		return nil
	}
	i := slices.IndexFunc(sections, func(o *Section) bool { return o.node == s.node })
	heir, start := sections[max(i-1, 0)], false
	if i == 0 {
		heir, start = sections[1], true
	}
	list, err := heir.members()
	if err != nil {
		return err
	}
	var ids []string
	for e := range s.node.Child(nsP14, "sldIdLst").Elements() {
		ids = append(ids, attr(e, "id"))
	}
	if start {
		slices.Reverse(ids)
	}
	for _, id := range ids {
		if start {
			_, err = list.PrependXML(sectionEntry(id))
		} else {
			_, err = list.AppendXML(sectionEntry(id))
		}
		if err != nil {
			return err
		}
	}
	return s.node.Remove()
}
