package spreadsheet

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/ole"
)

const pictureShape = "_x0000_t75"

// AddObject puts an embedded object with its top-left corner at a cell, shown
// as its preview picture in a box of width by height EMUs, 914400 to the inch;
// a zero size is an inch. It moves and sizes with nothing: its anchor is that
// of the cells it covered when added. It fails with [diag.ErrInvalid] if the
// cell is not valid, the embedding has no data, or its preview is not a PNG,
// JPEG, TIFF, BMP, EMF or WMF picture. [ole.Objects] lists the objects of [Workbook.Package].
func (s *Sheet) AddObject(at Ref, e ole.Embedding, width, height drawing.EMU) error {
	comments, err := s.comments()
	if err != nil {
		return err
	}
	if width == 0 {
		width = 914400
	}
	if height == 0 {
		height = 914400
	}
	picture := Picture{Data: e.Picture(), ContentType: "image/png", Extension: "png"}
	var known bool
	if picture.ContentType, picture.Extension, known = previewType(picture.Data); !known {
		return invalid("xlsx.object", "the preview of an object is a PNG, JPEG, TIFF, BMP, EMF or WMF picture")
	}
	if !at.Valid() || width < 0 || height < 0 || len(e.Data) == 0 {
		return invalid("xlsx.object", "an object needs a cell, data and a size")
	}
	rels, err := s.part.Relationships()
	if err != nil {
		return err
	}
	drawing := comments.drawing
	if drawing == nil {
		if _, ok := rels.First(relType(s.wb.pkg, relVML)); ok {
			return invalid("xlsx.drawing-unreadable", "the sheet's legacy drawing cannot be read")
		}
		block := strconv.Itoa(s.wb.nextShapeBlock())
		data := `<xml xmlns:v="` + nsVML + `" xmlns:o="` + nsVMLo + `" xmlns:x="` + nsVMLx + `">` +
			`<o:shapelayout v:ext="edit"><o:idmap v:ext="edit" data="` + block + `"/></o:shapelayout></xml>`
		if drawing, err = s.newRelated("drawings/vmlDrawing#", ".vml", ctVML, relVML, []byte(data)); err != nil {
			return err
		}
		comments.drawing = drawing
	}
	media, err := s.wb.media(picture)
	if err != nil {
		return err
	}
	object, err := e.AddPart(s.wb.pkg, "/xl/embeddings")
	if err != nil {
		return err
	}
	drawingRels, err := drawing.part.Relationships()
	if err != nil {
		return err
	}
	shown := drawingRels.Add(relType(s.wb.pkg, relImage), media)
	preview := rels.Add(relType(s.wb.pkg, relImage), media)
	data := rels.Add(e.RelationshipType(s.wb.pkg.Strict()), object)

	root := drawing.root()
	block, used, hasType := 1, 0, false
	for n := range root.Descendants() {
		if n.Is(nsVMLo, "idmap") {
			first, _, _ := strings.Cut(attr(n, "data"), ",")
			if v, err := strconv.Atoi(first); err == nil {
				block = v
			}
		}
		if id, ok := strings.CutPrefix(attr(n, "id"), "_x0000_s"); ok {
			if v, err := strconv.Atoi(id); err == nil {
				used = max(used, v)
			}
		}
		hasType = hasType || n.Is(nsVML, "shapetype") && attr(n, "id") == pictureShape
	}
	id := max(used+1, block*1024+1)
	if !hasType {
		if _, err := root.AppendXML(`<v:shapetype xmlns:v="` + nsVML + `" xmlns:o="` + nsVMLo + `" id="` + pictureShape +
			`" coordsize="21600,21600" o:spt="75" o:preferrelative="t" path="m@4@5l@4@11@9@11@9@5xe" filled="f" stroked="f">` +
			`<v:stroke joinstyle="miter"/><v:path o:extrusionok="f" gradientshapeok="t" o:connecttype="rect"/></v:shapetype>`); err != nil {
			return err
		}
	}
	// The far corner, counting the sizes of the columns and rows covered.
	corner := func(n int, left int64, size func(int) int64, limit int) (int, int64) {
		for n < limit && left >= size(n) {
			left -= size(n)
			n++
		}
		return n, min(left, size(n))
	}
	col, colOff := corner(at.Column, int64(width), s.columnEMU, MaxColumns)
	row, rowOff := corner(at.Row, int64(height), s.rowEMU, MaxRows)
	points := func(v int64) string { return strconv.FormatFloat(float64(v)/12700, 'f', -1, 64) + "pt" }
	shape := `<v:shape xmlns:v="` + nsVML + `" xmlns:o="` + nsVMLo + `" xmlns:x="` + nsVMLx + `" id="_x0000_s` +
		strconv.Itoa(id) + `" type="#` + pictureShape + `" style="position:absolute;width:` + points(int64(width)) + `;height:` +
		points(int64(height)) + `;z-index:1" o:ole=""><v:imagedata o:relid="` + markup.Escape(shown.ID) + `" o:title=""/>` +
		`<x:ClientData ObjectType="Pict"><x:SizeWithCells/><x:Anchor>` +
		fmt.Sprintf("%d, 0, %d, 0, %d, %d, %d, %d", at.Column-1, at.Row-1, col-1, colOff/emuPixel, row-1, rowOff/emuPixel) +
		`</x:Anchor><x:CF>Pict</x:CF><x:AutoPict/></x:ClientData></v:shape>`
	if _, err := root.AppendXML(shape); err != nil {
		return err
	}
	drawing.touch()

	rel, _ := rels.First(relVML)
	if err := s.nameLegacyDrawing(rel.ID); err != nil {
		return err
	}
	prefix := relPrefix(s.frame.Root(), s.wb.pkg.Strict())
	list, err := ensure(s.frame.Root(), worksheetOrder, "oleObjects")
	if err != nil {
		return err
	}
	space := nsSD
	if s.wb.pkg.Strict() {
		space = strictSD
	}
	tag := func(name string) string {
		if p := list.Prefix(); p != "" {
			return p + ":" + name
		}
		return name
	}
	// The corners are elements of the sheet's own namespace that hold elements
	// of the drawing one: Excel refuses them as xdr:from and xdr:to.
	marker := func(name string, col int, colOff int64, row int, rowOff int64) string {
		return "<" + tag(name) + "><xdr:col>" + itoa(col-1) + "</xdr:col><xdr:colOff>" + strconv.FormatInt(colOff, 10) +
			"</xdr:colOff><xdr:row>" + itoa(row-1) + "</xdr:row><xdr:rowOff>" + strconv.FormatInt(rowOff, 10) +
			"</xdr:rowOff></" + tag(name) + ">"
	}
	var progID bytes.Buffer
	escapeAttr(&progID, e.ProgID)
	open := "<" + tag("oleObject") + ` progId="` + progID.String() + `" shapeId="` + itoa(id) + `" ` +
		prefix + `:id="` + markup.Escape(data.ID) + `"`
	// As Excel writes it: the anchor for those who know it, and the object
	// alone for the others.
	if _, err := list.AppendXML(`<mc:AlternateContent xmlns:mc="` + markup.CompatibilityNamespace + `"><mc:Choice xmlns:x14="` + nsX14 + `" Requires="x14">` +
		open + "><" + tag("objectPr") + ` defaultSize="0" ` + prefix + `:id="` + markup.Escape(preview.ID) + `"><` +
		tag("anchor") + ` xmlns:xdr="` + space + `" moveWithCells="1">` +
		marker("from", at.Column, 0, at.Row, 0) + marker("to", col, colOff, row, rowOff) +
		"</" + tag("anchor") + "></" + tag("objectPr") + "></" + tag("oleObject") + ">" +
		"</mc:Choice><mc:Fallback>" + open + "/></mc:Fallback></mc:AlternateContent>"); err != nil {
		return err
	}
	s.changed()
	return nil
}

// previewType tells the kind of a preview picture from how it begins.
func previewType(b []byte) (contentType, extension string, ok bool) {
	begins := func(s string) bool { return bytes.HasPrefix(b, []byte(s)) }
	switch {
	case begins("\x89PNG\r\n\x1a\n"):
		return "image/png", "png", true
	case begins("\xff\xd8\xff"):
		return "image/jpeg", "jpeg", true
	case begins("II*\x00"), begins("MM\x00*"):
		return "image/tiff", "tiff", true
	case begins("BM"):
		return "image/bmp", "bmp", true
	case begins("\x01\x00\x00\x00") && len(b) >= 44 && string(b[40:44]) == " EMF":
		return "image/x-emf", "emf", true
	// A placeable header, or a metafile header of nine words.
	case begins("\xd7\xcd\xc6\x9a"), begins("\x01\x00\x09\x00"), begins("\x02\x00\x09\x00"):
		return "image/x-wmf", "wmf", true
	}
	return "", "", false
}
