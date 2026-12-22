package presentation

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Rect is the box of a shape on its surface.
type Rect struct{ X, Y, Width, Height drawing.EMU }

func (r Rect) xfrm(prefix string) string {
	return fmt.Sprintf(`<%s:xfrm><a:off x="%d" y="%d"/><a:ext cx="%d" cy="%d"/></%[1]s:xfrm>`, prefix, r.X, r.Y, r.Width, r.Height)
}

// writable says why a surface cannot be changed.
func (s *surface) writable() error {
	if s.p.pkg.Part(s.part.Name()) != s.part {
		return s.p.invalid("pptx.slide-removed", "the slide has been removed")
	}
	return s.Load()
}

// nextShapeID returns an id no shape of the surface has, alternate content
// included.
func (s *surface) nextShapeID() uint32 {
	id := uint32(1)
	for n := range s.tree().Descendants() {
		if n.Is(nsP, "cNvPr") {
			id = max(id, uint32(intAttr(n, "id", 0)))
		}
	}
	return id + 1
}

// addToTree puts a shape in front of all others.
func (s *surface) addToTree(xml string) (*Shape, error) {
	tree := s.tree()
	if tree.IsZero() {
		return nil, s.p.invalid("pptx.no-shape-tree", "the part has no shape tree")
	}
	var n markup.Node
	var err error
	if ext := tree.Child(nsP, "extLst"); !ext.IsZero() {
		n, err = s.p.insertBefore(ext, xml)
	} else {
		n, err = s.p.appendTo(tree, xml)
	}
	if err != nil {
		return nil, err
	}
	return &Shape{n, s}, nil
}

func (s *surface) checkBox(box Rect) error {
	if err := s.writable(); err != nil {
		return err
	}
	if box.Width < 0 || box.Height < 0 {
		return s.p.invalid("pptx.bounds", "a width or height is negative")
	}
	return nil
}

func nonVisualXML(kind string, id uint32, name, locks, extra string) string {
	return fmt.Sprintf(`<p:nv%[1]sPr><p:cNvPr id="%[2]d" name="%[3]s %[4]d"/><p:cNv%[1]sPr%[5]s>%[6]s</p:cNv%[1]sPr><p:nvPr/></p:nv%[1]sPr>`,
		kind, id, name, id-1, locks, extra)
}

// AddTextBox adds a text box in front of the other shapes, holding the text, a
// line feed ending a paragraph. The box grows with its text.
func (s *surface) AddTextBox(box Rect, text string) (*Shape, error) {
	if err := s.checkBox(box); err != nil {
		return nil, err
	}
	sh, err := s.addToTree("<p:sp>" + nonVisualXML("Sp", s.nextShapeID(), "TextBox", ` txBox="1"`, "") +
		"<p:spPr>" + box.xfrm("a") + `<a:prstGeom prst="rect"><a:avLst/></a:prstGeom><a:noFill/></p:spPr>` +
		`<p:txBody><a:bodyPr wrap="square" rtlCol="0"><a:spAutoFit/></a:bodyPr><a:lstStyle/><a:p/></p:txBody></p:sp>`)
	if err != nil {
		return nil, err
	}
	return sh, sh.SetText(text)
}

// AddShape adds a preset shape, such as "rect", "ellipse" or "rightArrow"
// (ECMA-376 Part 1, 20.1.10.56), in front of the other shapes, filled and
// outlined in the first accent colour of the theme.
func (s *surface) AddShape(preset string, box Rect) (*Shape, error) {
	if err := s.checkBox(box); err != nil {
		return nil, err
	}
	if !isPreset(preset) {
		return nil, s.p.invalid("pptx.unknown-preset", "not a preset shape: "+preset)
	}
	return s.addToTree("<p:sp>" + nonVisualXML("Sp", s.nextShapeID(), "Shape", "", "") +
		"<p:spPr>" + box.xfrm("a") + `<a:prstGeom prst="` + preset + `"><a:avLst/></a:prstGeom></p:spPr>` +
		`<p:style><a:lnRef idx="2"><a:schemeClr val="accent1"><a:shade val="50000"/></a:schemeClr></a:lnRef>` +
		`<a:fillRef idx="1"><a:schemeClr val="accent1"/></a:fillRef><a:effectRef idx="0"><a:schemeClr val="accent1"/></a:effectRef>` +
		`<a:fontRef idx="minor"><a:schemeClr val="lt1"/></a:fontRef></p:style>` +
		`<p:txBody><a:bodyPr rtlCol="0" anchor="ctr"/><a:lstStyle/><a:p><a:pPr algn="ctr"/></a:p></p:txBody></p:sp>`)
}

// pictureType tells a picture format from its first bytes.
func pictureType(b []byte) (contentType, ext string) {
	has := func(prefix string) bool { return bytes.HasPrefix(b, []byte(prefix)) }
	switch {
	case has("\x89PNG\r\n\x1a\n"):
		return "image/png", "png"
	case has("\xff\xd8\xff"):
		return "image/jpeg", "jpeg"
	case has("GIF87a") || has("GIF89a"):
		return "image/gif", "gif"
	case has("BM"):
		return "image/bmp", "bmp"
	case has("II*\x00") || has("MM\x00*"):
		return "image/tiff", "tiff"
	case has("\x01\x00\x00\x00") && len(b) > 44 && string(b[40:44]) == " EMF":
		return "image/x-emf", "emf"
	case has("\xd7\xcd\xc6\x9a"):
		return "image/x-wmf", "wmf"
	}
	return "", ""
}

// embed makes a picture a part, or finds the one with the same content, and
// returns the id of the surface's relationship to it.
func (s *surface) embed(data []byte) (string, error) {
	contentType, ext := pictureType(data)
	if contentType == "" {
		return "", s.p.invalid("pptx.unknown-picture", "the data is not a PNG, JPEG, GIF, BMP, TIFF, EMF or WMF picture")
	}
	var part *opc.Part
	for q := range s.p.pkg.Parts() {
		if q.ContentType() == contentType {
			if old, err := q.Data(); err == nil && bytes.Equal(old, data) {
				part = q
				break
			}
		}
	}
	rels, err := s.part.Relationships()
	if err != nil {
		return "", err
	}
	if part == nil {
		if part, err = s.p.pkg.Add(s.p.nextName(s.p.dir()+"/media/image1."+ext), contentType, slices.Clone(data)); err != nil {
			return "", err
		}
	}
	for rel := range rels.ByType(relImage) {
		if rels.Part(rel) == part {
			return rel.ID, nil
		}
	}
	return rels.Add(s.p.relType(relImage), part).ID, nil
}

// AddPicture adds a picture in front of the other shapes, stretched to the box.
// The data is a PNG, JPEG, GIF, BMP, TIFF, EMF or WMF file.
func (s *surface) AddPicture(data []byte, box Rect) (*Shape, error) {
	if err := s.checkBox(box); err != nil {
		return nil, err
	}
	if s.tree().IsZero() {
		return nil, s.p.invalid("pptx.no-shape-tree", "the part has no shape tree")
	}
	rid, err := s.embed(data)
	if err != nil {
		return nil, err
	}
	return s.addToTree("<p:pic>" + nonVisualXML("Pic", s.nextShapeID(), "Picture", "", `<a:picLocks noChangeAspect="1"/>`) +
		`<p:blipFill><a:blip r:embed="` + markup.Escape(rid) + `"/><a:stretch><a:fillRect/></a:stretch></p:blipFill>` +
		"<p:spPr>" + box.xfrm("a") + `<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr></p:pic>`)
}

const tableURI = "http://schemas.openxmlformats.org/drawingml/2006/table"

// The most rows or columns a table is made or grown to here.
const maxTableSide = 1000

// AddTable adds a table of empty cells in front of the other shapes, with the
// look of a new table in PowerPoint: a header row and banded rows. The columns
// share the width of the box and the rows its height.
func (s *surface) AddTable(rows, columns int, box Rect) (*Shape, error) {
	if err := s.checkBox(box); err != nil {
		return nil, err
	}
	if rows < 1 || columns < 1 || rows > maxTableSide || columns > maxTableSide {
		return nil, s.p.invalid("pptx.table-size", "a table has 1 to "+strconv.Itoa(maxTableSide)+" rows and columns")
	}
	var b strings.Builder
	id := s.nextShapeID()
	fmt.Fprintf(&b, `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="%d" name="Table %d"/><p:cNvGraphicFramePr><a:graphicFrameLocks noGrp="1"/></p:cNvGraphicFramePr><p:nvPr/></p:nvGraphicFramePr>`, id, id-1)
	uri := tableURI
	if s.p.pkg.Strict() {
		uri = strictBase + "drawingml/table"
	}
	b.WriteString(box.xfrm("p") + `<a:graphic><a:graphicData uri="` + uri + `"><a:tbl><a:tblPr firstRow="1" bandRow="1"><a:tableStyleId>{5C22544A-7EE6-4342-B048-85BDC9FD1C3A}</a:tableStyleId></a:tblPr><a:tblGrid>`)
	// The last column and row take what does not divide.
	share := func(total drawing.EMU, n, i int) drawing.EMU {
		if i == n-1 {
			return total - total/drawing.EMU(n)*drawing.EMU(n-1)
		}
		return total / drawing.EMU(n)
	}
	for c := range columns {
		fmt.Fprintf(&b, `<a:gridCol w="%d"/>`, share(box.Width, columns, c))
	}
	b.WriteString("</a:tblGrid>")
	for r := range rows {
		fmt.Fprintf(&b, `<a:tr h="%d">`, share(box.Height, rows, r))
		b.WriteString(strings.Repeat(`<a:tc><a:txBody><a:bodyPr/><a:lstStyle/><a:p/></a:txBody><a:tcPr/></a:tc>`, columns))
		b.WriteString("</a:tr>")
	}
	b.WriteString("</a:tbl></a:graphicData></a:graphic></p:graphicFrame>")
	return s.addToTree(b.String())
}

// SetBackground gives the surface a background of its own: a solid, gradient or
// pattern fill, or none. An unset fill removes it, so that the inherited one
// shows again. See SetBackgroundPicture for a picture.
func (s *surface) SetBackground(f drawing.Fill) error {
	if err := s.writable(); err != nil {
		return err
	}
	if f.Kind == drawing.PictureFill || f.Kind == drawing.GroupFill {
		return s.p.invalid("pptx.background-fill", "a background set here cannot be a picture or group fill")
	}
	return s.setBackground(f.XML())
}

// SetBackgroundPicture gives the surface a picture, stretched over it, as its
// background. The data is as for AddPicture.
func (s *surface) SetBackgroundPicture(data []byte) error {
	if err := s.writable(); err != nil {
		return err
	}
	if s.Node().Child(nsP, "cSld").IsZero() {
		return s.p.invalid("pptx.no-shape-tree", "the part has no slide data")
	}
	rid, err := s.embed(data)
	if err != nil {
		return err
	}
	return s.setBackground(`<a:blipFill dpi="0" rotWithShape="1"><a:blip r:embed="` + markup.Escape(rid) + `"/><a:srcRect/><a:stretch><a:fillRect/></a:stretch></a:blipFill>`)
}

// setBackground replaces p:bg with one of the fill, removes it for "", and
// lets go of what the old one used.
func (s *surface) setBackground(fill string) error {
	data := s.Node().Child(nsP, "cSld")
	if data.IsZero() {
		return s.p.invalid("pptx.no-shape-tree", "the part has no slide data")
	}
	old := data.Child(nsP, "bg")
	ids := relationshipIDs(old)
	var err error
	switch xml := "<p:bg><p:bgPr>" + fill + "<a:effectLst/></p:bgPr></p:bg>"; {
	case fill == "" && old.IsZero():
		return nil
	case fill == "":
		err = old.Remove()
	case !old.IsZero():
		_, err = old.ReplaceXML(s.p.qualify(data, xml))
	default:
		_, err = data.PrependXML(s.p.qualify(data, xml))
	}
	if err != nil {
		return err
	}
	return s.release(ids)
}
