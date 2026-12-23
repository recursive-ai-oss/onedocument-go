package ods

import (
	"strconv"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/internal/odfchart"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// chart writes the chart of a graphic frame of a sheet's drawing as a chart
// object anchored like the frame.
func (w *writer) chart(s *spreadsheet.Sheet, part *opc.Part, frame markup.Node, a drawing.SheetAnchor,
	at func(spreadsheet.Ref) *extra) error {
	var reference, name markup.Node
	for d := range frame.Descendants() {
		switch d.LocalName() {
		case "chart":
			reference = d
		case "cNvPr":
			name = d
		}
	}
	if reference.IsZero() {
		w.lose("graphic-frames", "a diagram or other object is left out")
		return nil
	}
	if w.charts.Package == nil {
		w.charts.Package = w.wb.Package()
	}
	id, _ := reference.Attr(nsRel, "id")
	c := w.charts.Of(part, id)
	if c == nil || w.objects >= maxItems {
		w.lose("charts", "a chart that cannot be read is left out")
		return nil
	}

	from := spreadsheet.Ref{Row: a.From.Row + 1, Column: a.From.Column + 1}
	x, y := int64(a.From.ColumnOffset), int64(a.From.RowOffset)
	if a.Kind == drawing.AbsoluteAnchor || !from.Valid() {
		from, x, y = spreadsheet.Ref{Row: 1, Column: 1}, 0, 0
		w.lose("chart-positions", "a chart placed on the sheet is put at its first cell")
	}
	cx, cy := int64(a.Extent.CX), int64(a.Extent.CY)
	var end []string
	if a.Kind == drawing.TwoCellAnchor {
		to := spreadsheet.Ref{Row: a.To.Row + 1, Column: a.To.Column + 1}
		cx = distance(a.From.Column+1, a.To.Column+1, x, int64(a.To.ColumnOffset), func(n int) int64 {
			if width, ok := s.Column(n).WidthChars(); ok {
				return int64(width*7+0.5) * 9525
			}
			return 64 * 9525
		})
		cy = distance(a.From.Row+1, a.To.Row+1, y, int64(a.To.RowOffset), func(n int) int64 {
			if height, ok := s.Row(n).HeightPoints(); ok {
				return int64(height * 12700)
			}
			return 20 * 9525
		})
		if to.Valid() {
			end = []string{"table:end-cell-address", quoteSheet(s.Name()) + "." + to.String(),
				"table:end-x", emuText(int64(a.To.ColumnOffset)), "table:end-y", emuText(int64(a.To.RowOffset))}
		}
	}
	if cx <= 0 || cy <= 0 {
		cx, cy = 4572000, 2743200
	}
	o, losses := odfchart.Write(c, odfchart.Options{Width: float64(cx) / 12700, Height: float64(cy) / 12700, Hosted: true})
	for _, l := range losses {
		w.lose(l.Code, l.Message)
	}
	if o == nil {
		return nil
	}
	w.objects++
	w.chartObjects = append(w.chartObjects, o)
	body := odfchart.Reference(w.objects, o)
	if description, _ := name.Attr("", "descr"); description != "" {
		body += "<svg:desc>" + escape(description) + "</svg:desc>"
	}
	title, _ := name.Attr("", "name")
	if title == "" {
		title = "Chart " + strconv.Itoa(w.objects)
	}
	attrs := append([]string{"draw:name", title, "svg:x", emuText(x), "svg:y", emuText(y), "svg:width", emuText(cx),
		"svg:height", emuText(cy)}, end...)
	at(from).frames.WriteString(element("draw:frame", body, attrs...))
	return nil
}

// distance is how far apart between two offsets in the columns or rows from first to
// last.
func distance(first, last int, offset, endOffset int64, size func(int) int64) int64 {
	total := endOffset - offset
	for n := first; n < last && n < first+4096; n++ {
		total += size(n)
	}
	return total
}

func emuText(v int64) string {
	return strconv.FormatFloat(float64(max(0, v))/12700, 'f', -1, 64) + "pt"
}

// storeCharts adds the chart objects the frames refer to.
func (w *writer) storeCharts(p *odf.Package) error {
	for i, o := range w.chartObjects {
		if err := odfchart.Store(p, i+1, o); err != nil {
			return err
		}
	}
	return nil
}

// extendedChart reports an anchor that holds a chart of the newer kinds, whose
// fallback is only a shape.
func extendedChart(anchor markup.Node) bool {
	for d := range anchor.Descendants() {
		if d.Is("http://schemas.microsoft.com/office/drawing/2014/chartex", "chart") {
			return true
		}
	}
	return false
}
