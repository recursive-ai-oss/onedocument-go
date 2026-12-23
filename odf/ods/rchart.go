package ods

import (
	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/internal/odfchart"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// chartFrame is a chart object waiting for its sheet.
type chartFrame struct {
	at            spreadsheet.Ref
	doc           *odfchart.Document
	width, height int64
	name, descr   string
}

// chart takes a frame that shows an embedded object.
func (r *reader) chart(s *sheetState, frame, object markup.Node, at spreadsheet.Ref) {
	d, err := odfchart.Find(r.p, object)
	if err != nil {
		r.lose("charts", "a chart that cannot be read is left out")
		return
	}
	if d == nil {
		r.lose("embedded-objects", "an embedded object that is not a chart is left out")
		return
	}
	if !r.item() {
		return
	}
	c := chartFrame{at: at, doc: d, width: emu(attr(frame, odf.NSSVG, "width")), height: emu(attr(frame, odf.NSSVG, "height")),
		name: attr(frame, odf.NSDraw, "name"), descr: frame.Child(odf.NSSVG, "desc").Text()}
	if c.width <= 0 || c.height <= 0 {
		c.width, c.height = 4572000, 2743200
	}
	s.charts = append(s.charts, c)
}

// addChart converts a chart once every cell it may read is in the workbook.
func (r *reader) addChart(wb *spreadsheet.Workbook, s *sheetState, f chartFrame) {
	converted, losses := f.doc.Convert(true)
	for _, l := range losses {
		r.lose(l.Code, l.Message)
	}
	if converted == nil {
		return
	}
	data := converted.XML
	// A chart without a table of its own takes its values from the cells.
	if len(converted.Table) == 0 {
		if c, err := chart.Read(data, chart.WithLimits(r.c.lim)); err == nil && c.Refresh(wb) > 0 {
			data = c.Bytes()
		}
	}
	if err := bridge.AddChart(s.out, f.at.Row, f.at.Column, drawing.EMU(f.width), drawing.EMU(f.height), data, f.name, f.descr); err != nil {
		r.lose("charts", "a chart cannot be stored")
	}
}
