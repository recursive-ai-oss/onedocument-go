package presentation

import (
	"fmt"
	"path"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// nextName returns a part name that is free, made from like by replacing the
// number before its extension.
func (p *Presentation) nextName(like string) string {
	ext := path.Ext(like)
	if stem := strings.TrimSuffix(like, ext); stem == strings.TrimRight(stem, "0123456789") && p.pkg.Part(like) == nil {
		return like
	}
	stem := strings.TrimRight(strings.TrimSuffix(like, ext), "0123456789")
	for i := 1; ; i++ {
		if name := stem + strconv.Itoa(i) + ext; p.pkg.Part(name) == nil {
			return name
		}
	}
}

// dir returns the folder of the presentation part.
func (p *Presentation) dir() string { return strings.TrimSuffix(path.Dir(p.main.Name()), "/") }

const xmlDeclaration = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\r\n"

// partXML returns a new part whose root is p:local with the given content.
func (p *Presentation) partXML(local, attrs, content string) []byte {
	return []byte(xmlDeclaration + "<p:" + local + ` xmlns:a="` + p.namespace(nsA) + `" xmlns:r="` + p.namespace(nsR) +
		`" xmlns:p="` + p.namespace(nsP) + `"` + attrs + ">" + content + "</p:" + local + ">")
}

const groupProperties = `<p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>`

// placeholderXML writes an empty placeholder shape that takes everything but its
// identity from the placeholder it stands on. ph is the text of a p:ph's
// attributes.
func placeholderXML(id uint32, name, ph string, body string) string {
	s := fmt.Sprintf(`<p:sp><p:nvSpPr><p:cNvPr id="%d" name="%s"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr><p:ph%s/></p:nvPr></p:nvSpPr><p:spPr/>`,
		id, markup.Escape(name), ph)
	if body != "" {
		s += "<p:txBody><a:bodyPr/><a:lstStyle/>" + body + "</p:txBody>"
	}
	return s + "</p:sp>"
}

// phAttributes returns the attributes of the p:ph of a shape that identify the
// placeholder.
func phAttributes(s *Shape) string {
	var b strings.Builder
	for _, name := range []string{"type", "orient", "sz", "idx"} {
		if v, ok := s.ph().Attr("", name); ok {
			b.WriteString(" " + name + `="` + markup.Escape(v) + `"`)
		}
	}
	return b.String()
}

// AddSlide adds a slide with the layout at the end. The slide has an empty
// placeholder for each placeholder of the layout except date, footer, header
// and slide number; see [Slide.SetFooters] for those.
func (p *Presentation) AddSlide(layout *Layout) (*Slide, error) {
	if err := p.usable(); err != nil {
		return nil, err
	}
	return p.InsertSlide(p.SlideCount(), layout)
}

// InsertSlide is [Presentation.AddSlide] at a position, from 0 to the number of
// slides.
func (p *Presentation) InsertSlide(at int, layout *Layout) (*Slide, error) {
	if err := p.usable(); err != nil {
		return nil, err
	}
	if layout == nil || layout.p != p || p.pkg.Part(layout.part.Name()) != layout.part {
		return nil, p.invalid("pptx.layout-not-found", "the layout is not one of this presentation")
	}
	if err := layout.Load(); err != nil {
		return nil, err
	}
	if at < 0 || at > p.SlideCount() {
		return nil, p.invalid("pptx.slide-index", "there is no slide position "+strconv.Itoa(at))
	}
	var b strings.Builder
	b.WriteString("<p:cSld><p:spTree>" + groupProperties)
	id := uint32(1)
	for _, sh := range placeholders(layout.surface) {
		ph, _ := sh.Placeholder()
		body := ""
		switch ph.Type {
		case PlaceholderDate, PlaceholderFooter, PlaceholderHeader, PlaceholderSlideNumber:
			continue
		case PlaceholderTitle, PlaceholderCenterTitle, PlaceholderSubtitle, PlaceholderBody, PlaceholderObject:
			body = "<a:p/>"
		}
		id++
		b.WriteString(placeholderXML(id, sh.Name(), phAttributes(sh), body))
	}
	b.WriteString("</p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr>")
	part, err := p.pkg.Add(p.nextName(p.dir()+"/slides/slide1.xml"), ctSlide, p.partXML("sld", "", b.String()))
	if err != nil {
		return nil, err
	}
	rels, err := part.Relationships()
	if err != nil {
		return nil, err
	}
	rels.Add(p.relType(relLayout), layout.part)
	return p.listPart(part, at)
}

// listPart makes a slide part the slide at a position.
func (p *Presentation) listPart(part *opc.Part, at int) (*Slide, error) {
	slides := p.listSlides()
	root := p.Node()
	list, err := p.ensureChild(root, nsP, "p", "sldIdLst", presentationOrder)
	if err != nil {
		return nil, err
	}
	rels, err := p.main.Relationships()
	if err != nil {
		return nil, err
	}
	// Slide ids are from 256 to below 2^31 (ECMA-376 Part 1, 19.7.13).
	used := map[int64]bool{}
	id := int64(256)
	for e := range list.Elements() {
		v := intAttr(e, "id", 0)
		used[v] = true
		id = max(id, v+1)
	}
	if id >= 1<<31 {
		for id = 256; used[id]; id++ {
		}
	}
	rel := rels.Add(p.relType(relSlide), part)
	entry := fmt.Sprintf(`<p:sldId id="%d"/>`, id)
	var n markup.Node
	if at < len(slides) {
		n, err = p.insertBefore(slides[at].entry(), entry)
	} else {
		n, err = p.appendTo(list, entry)
	}
	if err != nil {
		return nil, err
	}
	if err := p.setRelID(n, rel.ID); err != nil {
		return nil, err
	}
	p.relist()
	s := p.Slide(at)
	if err := p.placeInSection(s); err != nil {
		return nil, err
	}
	return s, nil
}

// MoveSlide moves a slide to a position, counted from zero. Where there are
// sections it joins that of the slide it now follows.
func (p *Presentation) MoveSlide(s *Slide, to int) error {
	if err := p.own(s); err != nil {
		return err
	}
	slides := p.listSlides()
	if to < 0 || to >= len(slides) {
		return p.invalid("pptx.slide-index", "there is no slide position "+strconv.Itoa(to))
	}
	from := s.Index()
	if from == to {
		return nil
	}
	target, entry := slides[to].entry(), s.entry()
	var err error
	if to > from {
		err = target.InsertAfter(entry)
	} else {
		err = target.InsertBefore(entry)
	}
	if err != nil {
		return err
	}
	p.relist()
	return p.placeInSection(s)
}

func (p *Presentation) own(s *Slide) error {
	if s == nil || s.p != p || s.Index() < 0 {
		return p.invalid("pptx.slide-removed", "the slide is not one of this presentation")
	}
	return nil
}

// reachable returns the parts that can be reached from a set of relationship
// targets, never passing into or through skip.
func reachable(roots []*opc.Part, skip *opc.Part) map[*opc.Part]bool {
	seen := map[*opc.Part]bool{}
	queue := roots
	for len(queue) > 0 {
		part := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if part == nil || part == skip || seen[part] {
			continue
		}
		seen[part] = true
		queue = append(queue, targets(part)...)
	}
	return seen
}

func targets(part *opc.Part) []*opc.Part {
	rels, err := part.Relationships()
	if err != nil {
		return nil
	}
	var out []*opc.Part
	for rel := range rels.All() {
		if t := rels.Part(rel); t != nil {
			out = append(out, t)
		}
	}
	return out
}

// RemoveSlide removes a slide with the parts only it uses, its notes among them.
// Links to it from other slides are removed.
func (p *Presentation) RemoveSlide(s *Slide) error {
	if err := p.own(s); err != nil {
		return err
	}
	rels, err := p.main.Relationships()
	if err != nil {
		return err
	}
	entry := s.entry()
	rid, id := relID(entry), attr(entry, "id")
	if err := p.dropFromShows(rid); err != nil {
		return err
	}
	if err := p.dropFromSections(id); err != nil {
		return err
	}
	if err := entry.Remove(); err != nil {
		return err
	}
	rels.Remove(rid)
	candidates := reachable([]*opc.Part{s.part}, nil)
	var roots []*opc.Part
	for rel := range p.pkg.Relationships().All() {
		roots = append(roots, p.pkg.Relationships().Part(rel))
	}
	keep := reachable(roots, s.part)
	for part := range keep {
		if err := p.unlink(part, s.part); err != nil {
			return err
		}
	}
	// In the order the parts are stored, so that the result does not depend on
	// the order of a map.
	var doomed []*opc.Part
	for part := range p.pkg.Parts() {
		if candidates[part] && !keep[part] {
			doomed = append(doomed, part)
		}
	}
	for _, part := range doomed {
		p.drop(part)
	}
	p.relist()
	return nil
}

func (p *Presentation) drop(part *opc.Part) {
	p.pkg.Remove(part.Name())
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.docs, part)
}

// unlink removes the relationships of a part to target, and the hyperlinks that
// use them.
func (p *Presentation) unlink(part, target *opc.Part) error {
	rels, err := part.Relationships()
	if err != nil {
		return nil
	}
	var ids []string
	for rel := range rels.All() {
		if rels.Part(rel) == target {
			ids = append(ids, rel.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	d, err := p.xml(part)
	if err != nil {
		return err
	}
	for _, id := range ids {
		var links []markup.Node
		for n := range d.Root().Descendants() {
			// Links, and the slides the outline view lists (ECMA-376 Part 1,
			// 19.2.2.9).
			use := n.Is(nsA, "hlinkClick") || n.Is(nsA, "hlinkHover") || n.Is(nsA, "hlinkMouseOver") ||
				n.Is(nsP, "sld") && n.Parent().Is(nsP, "sldLst")
			if use && relID(n) == id {
				links = append(links, n)
			}
		}
		for _, n := range links {
			if err := n.Remove(); err != nil {
				return err
			}
		}
		rels.Remove(id)
	}
	return nil
}

// dropFromShows takes a slide out of the custom shows.
func (p *Presentation) dropFromShows(rid string) error {
	for show := range p.Node().Child(nsP, "custShowLst").Elements() {
		for e := range show.Child(nsP, "sldLst").Elements() {
			if relID(e) == rid {
				if err := e.Remove(); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
