package presentation

import (
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// SetText replaces the text of the shape, a line feed ending a paragraph and a
// vertical tab a line. Every paragraph takes the paragraph properties of the
// first one there was, and the run properties of its first run. Only a shape of
// [KindShape] holds text; see [Table.Cell] for the text of a table.
func (s *Shape) SetText(text string) error {
	if err := s.surface.writable(); err != nil {
		return err
	}
	if s.Kind() != KindShape {
		return s.surface.p.invalid("pptx.no-text", "a "+s.Kind().String()+" holds no text of its own")
	}
	body := s.node.Child(nsP, "txBody")
	if body.IsZero() {
		const empty = "<p:txBody><a:bodyPr/><a:lstStyle/><a:p/></p:txBody>"
		var err error
		if ext := s.node.Child(nsP, "extLst"); !ext.IsZero() {
			body, err = s.surface.p.insertBefore(ext, empty)
		} else {
			body, err = s.surface.p.appendTo(s.node, empty)
		}
		if err != nil {
			return err
		}
	}
	return s.surface.p.setBodyText(body, text)
}

// SetTransform gives the shape a position, size, rotation and flips of its own.
func (s *Shape) SetTransform(t drawing.Transform) error {
	if err := s.surface.writable(); err != nil {
		return err
	}
	switch s.node.LocalName() {
	case "contentPart":
		return s.surface.p.invalid("pptx.no-properties", "a content part is positioned by its own markup")
	case "graphicFrame":
		n := s.node.Child(nsP, "xfrm")
		if n.IsZero() {
			return s.surface.p.invalid("pptx.no-properties", "the graphic frame has no p:xfrm")
		}
		return drawing.SetTransform(n, t)
	}
	return s.Properties().SetTransform(t)
}

// SetBounds moves and sizes the shape, keeping the rotation and flips it has or
// inherits.
func (s *Shape) SetBounds(box Rect) error {
	if box.Width < 0 || box.Height < 0 {
		return s.surface.p.invalid("pptx.bounds", "a width or height is negative")
	}
	t, _ := s.Transform()
	t.Offset = drawing.Some(drawing.Point{X: box.X, Y: box.Y})
	t.Extent = drawing.Some(drawing.Size{CX: box.Width, CY: box.Height})
	return s.SetTransform(t)
}

func (s *Shape) setNonVisual(name, value string) error {
	if err := s.surface.writable(); err != nil {
		return err
	}
	n := s.cNvPr()
	if n.IsZero() {
		return s.surface.p.invalid("pptx.no-properties", "the shape has no p:cNvPr")
	}
	if value == "" && name != "name" {
		n.RemoveAttr("", name)
		return nil
	}
	return n.SetAttr("", name, value)
}

// SetName renames the shape.
func (s *Shape) SetName(name string) error { return s.setNonVisual("name", name) }

// SetAltText sets the alternative text of the shape and its title; an empty
// string removes one.
func (s *Shape) SetAltText(description, title string) error {
	if err := s.setNonVisual("descr", description); err != nil {
		return err
	}
	return s.setNonVisual("title", title)
}

func (s *Shape) blip() markup.Node {
	return s.node.Child(nsP, "blipFill").Child(nsA, "blip")
}

// Picture returns the part that holds the picture of a picture shape, or nil
// when there is none in the package.
func (s *Shape) Picture() *opc.Part {
	id, _ := s.blip().Attr(nsR, "embed")
	return s.surface.p.byID(s.surface.part, id)
}

// LinkedPicture returns the address of the picture that a picture shape links
// to in place of holding it, "" when it links none. It is never fetched.
func (s *Shape) LinkedPicture() string {
	id, _ := s.blip().Attr(nsR, "link")
	rels, err := s.surface.part.Relationships()
	if err != nil {
		return ""
	}
	if rel, ok := rels.ByID(id); ok && rel.External {
		return rel.Target
	}
	return ""
}

// SetPicture puts another picture in a picture shape, keeping its place, crop
// and effects.
func (s *Shape) SetPicture(data []byte) error {
	if err := s.surface.writable(); err != nil {
		return err
	}
	blip := s.blip()
	if blip.IsZero() {
		return s.surface.p.invalid("pptx.not-a-picture", "the shape is not a picture")
	}
	old, _ := blip.Attr(nsR, "embed")
	id, err := s.surface.embed(data)
	if err != nil || id == old {
		return err
	}
	if err := blip.SetAttr(nsR, "embed", id); err != nil {
		return err
	}
	// A vector or high definition form of the old picture would win over the
	// new one.
	if ext := blip.Child(nsA, "extLst"); !ext.IsZero() {
		if err := ext.Remove(); err != nil {
			return err
		}
	}
	return s.surface.release([]string{old})
}

// Remove takes the shape off its surface, with the pictures and other parts
// only it uses.
func (s *Shape) Remove() error {
	if err := s.surface.writable(); err != nil {
		return err
	}
	ids := relationshipIDs(s.node)
	shapes := map[string]bool{}
	if id := attr(s.cNvPr(), "id"); id != "" {
		shapes[id] = true
	}
	for n := range s.node.Descendants() {
		if n.Is(nsP, "cNvPr") {
			shapes[attr(n, "id")] = true
		}
	}
	// Alternate content goes as a whole: its other branch is the same shape.
	if err := holder(s.node).Remove(); err != nil {
		return err
	}
	if err := s.surface.forget(shapes); err != nil {
		return err
	}
	return s.surface.release(ids)
}

// relationshipIDs returns the values of the relationship attributes of an
// element and of what it holds.
func relationshipIDs(root markup.Node) []string {
	if root.IsZero() {
		return nil
	}
	var ids []string
	note := func(n markup.Node) {
		for a := range n.Attrs() {
			if a.Name.Space == nsR && a.Value != "" {
				ids = append(ids, a.Value)
			}
		}
	}
	note(root)
	for n := range root.Descendants() {
		note(n)
	}
	return ids
}

// release removes those of the relationships that nothing names any more, and
// the parts that nothing then reaches.
func (s *surface) release(ids []string) error {
	rels, err := s.part.Relationships()
	if err != nil {
		return err
	}
	var loose []*opc.Part
	for _, id := range ids {
		rel, ok := rels.ByID(id)
		if !ok || referenced(s.Node(), id) {
			continue
		}
		if t := rels.Part(rel); t != nil {
			loose = append(loose, t)
		}
		rels.Remove(id)
	}
	if len(loose) == 0 {
		return nil
	}
	s.p.flush()
	candidates := reachable(loose, nil)
	var roots []*opc.Part
	for rel := range s.p.pkg.Relationships().All() {
		roots = append(roots, s.p.pkg.Relationships().Part(rel))
	}
	keep := reachable(roots, nil)
	var doomed []*opc.Part
	for part := range s.p.pkg.Parts() {
		if candidates[part] && !keep[part] {
			doomed = append(doomed, part)
		}
	}
	for _, part := range doomed {
		s.p.drop(part)
	}
	return nil
}
