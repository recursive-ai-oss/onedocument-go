package spreadsheet

import (
	"bytes"
	"strconv"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/opc"
)

// addChart puts a chart part into the drawing of the sheet, in a frame that
// moves and sizes with its cells.
func (s *Sheet) addChart(at Ref, width, height drawing.EMU, data []byte, name, description string) (*opc.Part, error) {
	if err := s.Load(); err != nil {
		return nil, err
	}
	if !at.Valid() || width <= 0 || height <= 0 {
		return nil, invalid("xlsx.chart", "a chart needs a cell and a size")
	}
	x, err := s.drawing()
	if err != nil {
		return nil, err
	}
	from, to := s.anchorMarkers(at, int64(width), int64(height))
	spaces := nsSD
	if s.wb.pkg.Strict() {
		spaces = strictSD
	}
	return s.wb.frameChart(x, data, name, description, func(frame string) string {
		return `<xdr:twoCellAnchor xmlns:xdr="` + spaces + `">` + from + to + frame + `<xdr:clientData/></xdr:twoCellAnchor>`
	})
}

// frameChart adds a chart part and the frame that shows it to a drawing; anchor
// puts the frame in its place.
func (w *Workbook) frameChart(x *xpart, data []byte, name, description string, anchor func(frame string) string) (*opc.Part, error) {
	part, err := w.newPart("charts/chart#", ".xml", ctChart, data)
	if err != nil {
		return nil, err
	}
	rels, err := x.part.Relationships()
	if err != nil {
		return nil, err
	}
	id := rels.Add(relType(w.pkg, relChart), part).ID
	shapes := 1
	for n := range x.root().Descendants() {
		if n.LocalName() == "cNvPr" {
			// The id 1 is the drawing's own.
			shapes = max(shapes, attrInt(n, "id", 0)+1)
		}
	}
	if name == "" {
		name = "Chart " + itoa(shapes)
	}
	var label, descr bytes.Buffer
	escapeAttr(&label, name)
	escapeAttr(&descr, description)
	spaces, main, rel, charts := nsSD, nsDrawing, nsRel, "http://schemas.openxmlformats.org/drawingml/2006/chart"
	if w.pkg.Strict() {
		spaces, main, rel, charts = strictSD, strictDrawing, strictRel, "http://purl.oclc.org/ooxml/drawingml/chart"
	}
	frame := `<xdr:graphicFrame xmlns:xdr="` + spaces + `" xmlns:a="` + main + `" macro=""><xdr:nvGraphicFramePr><xdr:cNvPr id="` + strconv.Itoa(shapes) + `" name="` + label.String() +
		`" descr="` + descr.String() + `"/><xdr:cNvGraphicFramePr/></xdr:nvGraphicFramePr>` +
		`<xdr:xfrm><a:off x="0" y="0"/><a:ext cx="0" cy="0"/></xdr:xfrm><a:graphic><a:graphicData uri="` + charts + `">` +
		`<c:chart xmlns:c="` + charts + `" xmlns:r="` + rel + `" r:id="` + id + `"/></a:graphicData></a:graphic></xdr:graphicFrame>`
	if _, err := x.root().AppendXML(anchor(frame)); err != nil {
		return nil, err
	}
	x.touch()
	return part, nil
}
