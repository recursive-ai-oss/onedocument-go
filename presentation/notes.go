package presentation

import (
	"fmt"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/opc"
)

// body returns the placeholder that holds the speaker notes.
func (n *Notes) body() *Shape {
	for sh := range n.Shapes() {
		if ph, ok := sh.Placeholder(); ok && ph.Type == PlaceholderBody {
			return sh
		}
	}
	return nil
}

// Text returns the speaker notes, a paragraph on a line.
func (n *Notes) Text() string {
	if b := n.body(); b != nil {
		return b.Text()
	}
	return ""
}

// NotesText returns the speaker notes of the slide, "" if it has none.
func (s *Slide) NotesText() string {
	if n := s.Notes(); n != nil {
		return n.Text()
	}
	return ""
}

// SetNotesText sets the speaker notes of the slide, a line feed ending a
// paragraph, and gives the slide a notes page if it has none.
func (s *Slide) SetNotesText(text string) error {
	if err := s.editable(); err != nil {
		return err
	}
	notes := s.Notes()
	if notes == nil {
		var err error
		if notes, err = s.addNotes(); err != nil {
			return err
		}
	}
	if err := notes.Load(); err != nil {
		return err
	}
	body := notes.body()
	if body == nil {
		tree := notes.tree()
		if tree.IsZero() {
			return s.p.invalid("pptx.no-shape-tree", "the notes page has no shape tree")
		}
		id := uint32(1)
		for sh := range notes.AllShapes() {
			id = max(id, sh.ID())
		}
		n, err := s.p.appendTo(tree, placeholderXML(id+1, "Notes Placeholder", ` type="body" idx="1"`, "<a:p/>"))
		if err != nil {
			return err
		}
		body = &Shape{n, notes.surface}
	}
	return body.SetText(text)
}

func (s *Slide) addNotes() (*Notes, error) {
	p := s.p
	master := p.related(p.main, relNotesMaster)
	if master == nil {
		var err error
		if master, err = p.addNotesMaster(); err != nil {
			return nil, err
		}
	}
	content := "<p:cSld><p:spTree>" + groupProperties +
		`<p:sp><p:nvSpPr><p:cNvPr id="2" name="Slide Image Placeholder 1"/><p:cNvSpPr><a:spLocks noGrp="1" noRot="1" noChangeAspect="1"/></p:cNvSpPr><p:nvPr><p:ph type="sldImg"/></p:nvPr></p:nvSpPr><p:spPr/></p:sp>` +
		placeholderXML(3, "Notes Placeholder 2", ` type="body" idx="1"`, "<a:p/>") +
		"</p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr>"
	part, err := p.pkg.Add(p.nextName(p.dir()+"/notesSlides/notesSlide1.xml"), ctNotes, p.partXML("notes", "", content))
	if err != nil {
		return nil, err
	}
	rels, err := part.Relationships()
	if err != nil {
		return nil, err
	}
	rels.Add(p.relType(relNotesMaster), master)
	rels.Add(p.relType(relSlide), s.part)
	if rels, err = s.part.Relationships(); err != nil {
		return nil, err
	}
	rels.Add(p.relType(relNotes), part)
	return s.Notes(), nil
}

// addNotesMaster makes the notes master a presentation needs before it can
// have notes pages, with a theme of its own.
func (p *Presentation) addNotesMaster() (*opc.Part, error) {
	theme, err := p.pkg.Add(p.nextName(p.dir()+"/theme/theme1.xml"), drawing.ThemeContentType, p.themeXML())
	if err != nil {
		return nil, err
	}
	size := p.NotesSize()
	if size.CX <= 0 || size.CY <= 0 {
		size = drawing.Size{CX: 6858000, CY: 9144000}
	}
	w, h := int64(size.CX), int64(size.CY)
	box := func(x, y, cx, cy int64) string {
		return fmt.Sprintf(`<a:xfrm><a:off x="%d" y="%d"/><a:ext cx="%d" cy="%d"/></a:xfrm>`, x, y, cx, cy)
	}
	content := "<p:cSld><p:spTree>" + groupProperties +
		`<p:sp><p:nvSpPr><p:cNvPr id="2" name="Slide Image Placeholder 1"/><p:cNvSpPr><a:spLocks noGrp="1" noRot="1" noChangeAspect="1"/></p:cNvSpPr><p:nvPr><p:ph type="sldImg" idx="2"/></p:nvPr></p:nvSpPr><p:spPr>` +
		box(w/10, h/10, w*8/10, h*35/100) + `<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr></p:sp>` +
		`<p:sp><p:nvSpPr><p:cNvPr id="3" name="Notes Placeholder 2"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr><p:ph type="body" sz="quarter" idx="3"/></p:nvPr></p:nvSpPr><p:spPr>` +
		box(w/10, h/2, w*8/10, h*4/10) + `<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr>` +
		`<p:txBody><a:bodyPr/><a:lstStyle/><a:p/></p:txBody></p:sp>` +
		"</p:spTree></p:cSld>" + colorMapXML + "<p:notesStyle>" + levels(1200, "+mn") + "</p:notesStyle>"
	part, err := p.pkg.Add(p.nextName(p.dir()+"/notesMasters/notesMaster1.xml"), ctNotesMaster, p.partXML("notesMaster", "", content))
	if err != nil {
		return nil, err
	}
	rels, err := part.Relationships()
	if err != nil {
		return nil, err
	}
	rels.Add(p.relType(relTheme), theme)
	return part, p.listNotesMaster(part)
}
