package spreadsheet

import (
	"bytes"
	"strconv"

	"recursiveai.org/go/onedocument/drawing"
)

// addChart puts a chart part into the drawing of the sheet, in a frame that
// moves and sizes with its cells. It is for the readers of other formats.
func (s *Sheet) addChart(at Ref, width, height drawing.EMU, data []byte, name, description string) error {
	if err := s.Load(); err != nil {
		return err
	}
	if !at.Valid() || width <= 0 || height <= 0 {
		return invalid("xlsx.chart", "a chart needs a cell and a size")
	}
	x, err := s.drawing()
	if err != nil {
		return err
	}
	part, err := s.wb.newPart("charts/chart#", ".xml", ctChart, data)
	if err != nil {
		return err
	}
	rels, err := x.part.Relationships()
	if err != nil {
		return err
	}
	id := rels.Add(relType(s.wb.pkg, relChart), part).ID
	shapes := 1
	for n := range x.root().Descendants() {
		if n.LocalName() == "cNvPr" {
			shapes = max(shapes, attrInt(n, "id", 0)+1)
		}
	}
	if name == "" {
		name = "Chart " + itoa(shapes)
	}
	var label, descr bytes.Buffer
	escapeAttr(&label, name)
	escapeAttr(&descr, description)
	from, to := s.anchorMarkers(at, int64(width), int64(height))
	spaces, main, rel, charts := nsSD, nsDrawing, nsRel, "http://schemas.openxmlformats.org/drawingml/2006/chart"
	if s.wb.pkg.Strict() {
		spaces, main, rel, charts = strictSD, strictDrawing, strictRel, "http://purl.oclc.org/ooxml/drawingml/chart"
	}
	fragment := `<xdr:twoCellAnchor xmlns:xdr="` + spaces + `" xmlns:a="` + main + `">` + from + to +
		`<xdr:graphicFrame macro=""><xdr:nvGraphicFramePr><xdr:cNvPr id="` + strconv.Itoa(shapes) + `" name="` + label.String() +
		`" descr="` + descr.String() + `"/><xdr:cNvGraphicFramePr/></xdr:nvGraphicFramePr>` +
		`<xdr:xfrm><a:off x="0" y="0"/><a:ext cx="0" cy="0"/></xdr:xfrm><a:graphic><a:graphicData uri="` + charts + `">` +
		`<c:chart xmlns:c="` + charts + `" xmlns:r="` + rel + `" r:id="` + id + `"/></a:graphicData></a:graphic></xdr:graphicFrame>` +
		`<xdr:clientData/></xdr:twoCellAnchor>`
	if _, err := x.root().AppendXML(fragment); err != nil {
		return err
	}
	x.touch()
	return nil
}
