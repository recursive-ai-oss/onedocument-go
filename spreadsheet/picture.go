package spreadsheet

import (
	"bytes"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

const (
	relImage      = nsRel + "/image"
	nsDrawing     = "http://schemas.openxmlformats.org/drawingml/2006/main"
	strictDrawing = "http://purl.oclc.org/ooxml/drawingml/main"
	strictSD      = "http://purl.oclc.org/ooxml/drawingml/spreadsheetDrawing"
	emuPixel      = 9525
)

// Picture is an image to be placed on a sheet.
type Picture struct {
	// Data is the image file, and ContentType and Extension say what it is,
	// such as "image/png" and "png". The image is not decoded.
	Data                   []byte
	ContentType, Extension string
	// Width and Height are its size in EMUs, 914400 to the inch. With both
	// zero a PNG, JPEG or GIF is placed at its natural size, its pixels at 96
	// to the inch; with one zero it follows the other in the picture's
	// proportions.
	Width, Height drawing.EMU
	// Description is the alternative text.
	Description string
}

// size fills in a zero width or height from the pixels of the image. It does
// nothing for one whose size cannot be read.
func (p *Picture) size() {
	var config image.Config
	var err error
	switch {
	case bytes.HasPrefix(p.Data, []byte("\x89PNG")):
		config, err = png.DecodeConfig(bytes.NewReader(p.Data))
	case bytes.HasPrefix(p.Data, []byte("\xff\xd8")):
		config, err = jpeg.DecodeConfig(bytes.NewReader(p.Data))
	case bytes.HasPrefix(p.Data, []byte("GIF8")):
		config, err = gif.DecodeConfig(bytes.NewReader(p.Data))
	default:
		return
	}
	if err != nil || config.Width <= 0 || config.Height <= 0 || p.Width < 0 || p.Height < 0 {
		return
	}
	// Sizes are bounded so that the products below cannot overflow.
	const most = 1 << 40
	w, h := float64(config.Width), float64(config.Height)
	switch {
	case p.Width == 0 && p.Height == 0:
		p.Width, p.Height = drawing.EMU(min(int64(config.Width), most/emuPixel)*emuPixel), drawing.EMU(min(int64(config.Height), most/emuPixel)*emuPixel)
	case p.Width == 0:
		p.Width = drawing.EMU(min(math.Round(float64(p.Height)*w/h), most))
	default:
		p.Height = drawing.EMU(min(math.Round(float64(p.Width)*h/w), most))
	}
}

// AddPicture puts a picture with its top-left corner at a cell. It moves with
// its cells and keeps its size. Pictures with the same bytes share one copy of
// them.
func (s *Sheet) AddPicture(at Ref, p Picture) error {
	if err := s.Load(); err != nil {
		return err
	}
	if p.Width == 0 || p.Height == 0 {
		p.size()
	}
	if !at.Valid() || p.Width <= 0 || p.Height <= 0 || p.ContentType == "" || p.Extension == "" {
		return invalid("xlsx.picture", "a picture needs a cell, a size and a type")
	}
	x, err := s.drawing()
	if err != nil {
		return err
	}
	media, err := s.wb.media(p)
	if err != nil {
		return err
	}
	rels, err := x.part.Relationships()
	if err != nil {
		return err
	}
	id := ""
	for rel := range rels.ByType(relType(s.wb.pkg, relImage)) {
		if rels.Part(rel) == media {
			id = rel.ID
		}
	}
	if id == "" {
		id = rels.Add(relType(s.wb.pkg, relImage), media).ID
	}
	shapes := 1
	for n := range x.root().Descendants() {
		if n.LocalName() == "cNvPr" {
			shapes = max(shapes, attrInt(n, "id", 0)+1)
		}
	}
	from, to := s.anchorMarkers(at, int64(p.Width), int64(p.Height))
	var descr bytes.Buffer
	escapeAttr(&descr, p.Description)
	spaces := nsSD
	drawing, rel := nsDrawing, nsRel
	if s.wb.pkg.Strict() {
		spaces, drawing, rel = strictSD, strictDrawing, strictRel
	}
	cx, cy := strconv.FormatInt(int64(p.Width), 10), strconv.FormatInt(int64(p.Height), 10)
	fragment := `<xdr:twoCellAnchor xmlns:xdr="` + spaces + `" xmlns:a="` + drawing + `" editAs="oneCell">` +
		from + to +
		`<xdr:pic><xdr:nvPicPr><xdr:cNvPr id="` + itoa(shapes) + `" name="Picture ` + itoa(shapes) + `" descr="` + descr.String() + `"/>` +
		`<xdr:cNvPicPr><a:picLocks noChangeAspect="1"/></xdr:cNvPicPr></xdr:nvPicPr><xdr:blipFill>` +
		`<a:blip xmlns:r="` + rel + `" r:embed="` + id + `"/><a:stretch><a:fillRect/></a:stretch></xdr:blipFill>` +
		`<xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="` + cx + `" cy="` + cy + `"/></a:xfrm>` +
		`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></xdr:spPr></xdr:pic><xdr:clientData/></xdr:twoCellAnchor>`
	if _, err := x.root().AppendXML(fragment); err != nil {
		return err
	}
	x.touch()
	return nil
}

// anchorMarkers are the xdr:from and xdr:to of an object of a size with its
// top-left corner at a cell.
func (s *Sheet) anchorMarkers(at Ref, width, height int64) (from, to string) {
	// The far corner, counting the sizes of the columns and rows it covers.
	corner := func(n int, left int64, size func(int) int64, limit int) (int, int64) {
		for n < limit && left >= size(n) {
			left -= size(n)
			n++
		}
		return n, min(left, size(n))
	}
	col, colOff := corner(at.Column, width, s.columnEMU, MaxColumns)
	row, rowOff := corner(at.Row, height, s.rowEMU, MaxRows)
	marker := func(name string, col int, colOff int64, row int, rowOff int64) string {
		return "<xdr:" + name + "><xdr:col>" + itoa(col-1) + "</xdr:col><xdr:colOff>" + strconv.FormatInt(colOff, 10) +
			"</xdr:colOff><xdr:row>" + itoa(row-1) + "</xdr:row><xdr:rowOff>" + strconv.FormatInt(rowOff, 10) +
			"</xdr:rowOff></xdr:" + name + ">"
	}
	return marker("from", at.Column, 0, at.Row, 0), marker("to", col, colOff, row, rowOff)
}

func escapeAttr(b *bytes.Buffer, s string) {
	for _, r := range s {
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '"':
			b.WriteString("&quot;")
		case r == '\t', r == '\n', r == '\r':
			b.WriteString("&#" + strconv.Itoa(int(r)) + ";")
		case r < 0x20 || r == 0xfffe || r == 0xffff:
		default:
			b.WriteRune(r)
		}
	}
}

// columnEMU and rowEMU give the drawn size of a column or row; the defaults
// are 64 and 20 pixels.
func (s *Sheet) columnEMU(n int) int64 {
	c := s.columnInfo(n)
	switch {
	case c.hidden:
		return 0
	case c.hasWidth:
		// ECMA-376 Part 1, 18.3.1.13, with a digit of 7 pixels.
		return int64((c.width*7+0.5)/1) * emuPixel
	}
	return 64 * emuPixel
}

func (s *Sheet) rowEMU(n int) int64 {
	if r := s.data.row(n); r != nil && r.ext != nil {
		if r.ext.hidden {
			return 0
		}
		if r.ext.hasHeight {
			return int64(r.ext.height * 12700)
		}
	}
	return 20 * emuPixel
}

func (w *Workbook) media(p Picture) (*opc.Part, error) {
	for part := range w.pkg.Parts() {
		if part.ContentType() != p.ContentType || !strings.HasPrefix(part.Name(), "/xl/media/") {
			continue
		}
		data, err := part.Data()
		if err != nil {
			return nil, err
		}
		if bytes.Equal(data, p.Data) {
			return part, nil
		}
	}
	return w.newPart("media/image#", "."+p.Extension, p.ContentType, bytes.Clone(p.Data))
}

// drawing returns the drawing of the sheet, adding one if it has none.
func (s *Sheet) drawing() (*xpart, error) {
	for _, part := range s.related(relDrawing) {
		return s.wb.xml(part)
	}
	space := nsSD
	if s.wb.pkg.Strict() {
		space = strictSD
	}
	x, err := s.newRelated("drawings/drawing#", ".xml", ctDrawing, relDrawing,
		[]byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`+"\n"+`<xdr:wsDr xmlns:xdr="`+space+`"></xdr:wsDr>`))
	if err != nil {
		return nil, err
	}
	rels, err := s.part.Relationships()
	if err != nil {
		return nil, err
	}
	rel, _ := rels.First(relType(s.wb.pkg, relDrawing))
	prefix := relPrefix(s.frame.Root(), s.wb.pkg.Strict())
	if _, err := insert(s.frame.Root(), worksheetOrder, el("drawing", prefix+":id", rel.ID)); err != nil {
		return nil, err
	}
	s.changed()
	return x, nil
}

// editTextBoxes calls f with the paragraphs (a:p elements) of the text boxes
// and shapes drawn on the sheet, once for each drawing that has any. When f
// reports that it changed them, the drawing is written again.
func (s *Sheet) editTextBoxes(f func(paragraphs []markup.Node) (changed bool)) error {
	if err := s.Load(); err != nil {
		return err
	}
	for _, part := range s.related(relDrawing) {
		x, err := s.wb.xml(part)
		if err != nil {
			return err
		}
		var list []markup.Node
		for n := range x.root().Descendants() {
			if n.LocalName() == "p" && n.Parent().LocalName() == "txBody" {
				list = append(list, n)
			}
		}
		if len(list) > 0 && f(list) {
			x.touch()
		}
	}
	return nil
}

// SetCommentText changes the text of the note on a cell, keeping the
// formatting of its first run. It does nothing where there is no note.
func (s *Sheet) SetCommentText(at Ref, text string) error {
	notes, err := s.comments()
	if err != nil || notes.legacy == nil {
		return err
	}
	if textTooLong(text) {
		return invalid("xlsx.comment-too-long", "a comment is too long")
	}
	for _, n := range commentNodes(notes.legacy) {
		if r, err := ParseRef(attr(n, "ref")); err != nil || r != at {
			continue
		}
		body := n.Child(nsMain, "text")
		if body.IsZero() {
			continue
		}
		format := ""
		if pr := body.Child(nsMain, "r").Child(nsMain, "rPr"); !pr.IsZero() {
			format = string(pr.XML())
		}
		var old []markup.Node
		for c := range body.Elements() {
			old = append(old, c)
		}
		for _, c := range old {
			c.Remove()
		}
		run := el("r").add(textElem("t", encodeText(text)))
		added, err := body.AppendXML(run.xml(body.Prefix()))
		if err != nil {
			return err
		}
		if format != "" {
			if _, err := added.PrependXML(format); err != nil {
				return err
			}
		}
		notes.legacy.touch()
	}
	return nil
}
