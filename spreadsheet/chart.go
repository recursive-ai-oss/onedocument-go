package spreadsheet

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/charthook"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

const (
	nsChartEx    = "http://schemas.microsoft.com/office/drawing/2014/chartex"
	ctChartsheet = "application/vnd.openxmlformats-officedocument.spreadsheetml.chartsheet+xml"
	// The size of a new chart, Excel's own: 5 inches by 3.
	chartWidth, chartHeight = 4572000, 2743200
)

// The most cells one reference of a chart may stand for here.
const maxChartCells = 1 << 20

// Chart is a chart of a sheet. It stays valid until it is removed.
type Chart struct {
	s       *Sheet
	drawing *opc.Part
	part    *opc.Part
	id      string // of the relationship from the drawing
	name    string
}

// Sheet is the sheet that shows the chart.
func (c *Chart) Sheet() *Sheet { return c.s }

// Name is the name of the frame, such as "Chart 1".
func (c *Chart) Name() string { return c.name }

// Part is the chart part.
func (c *Chart) Part() *opc.Part { return c.part }

// anchor finds the anchor of the drawing that holds the chart: the zero node
// for a chart sheet, a chart in a group of shapes and one that has been removed.
func (c *Chart) anchor() (*xpart, drawing.SheetAnchor, markup.Node) {
	if c.alive() != nil || c.s.kind != Worksheet {
		return nil, drawing.SheetAnchor{}, markup.Node{}
	}
	x, err := c.s.wb.xml(c.drawing)
	if err != nil {
		return nil, drawing.SheetAnchor{}, markup.Node{}
	}
	for n := range x.root().Elements() {
		if id, name := chartFrame(n); id != c.id || name != c.name || drawing.SheetObject(n).LocalName() != "graphicFrame" {
			continue
		}
		if a, ok := drawing.ParseSheetAnchor(n); ok {
			return x, a, n
		}
	}
	return nil, drawing.SheetAnchor{}, markup.Node{}
}

// At is the cell the top-left corner of the chart is in. It is false for a
// chart that no cell holds: that of a chart sheet, one placed at a fixed
// position and one in a group of shapes.
func (c *Chart) At() (Ref, bool) {
	_, a, n := c.anchor()
	if n.IsZero() || a.Kind == drawing.AbsoluteAnchor {
		return Ref{}, false
	}
	return Ref{Row: a.From.Row + 1, Column: a.From.Column + 1}, true
}

// Size is the size of the chart on its sheet, from the widths and heights of
// the cells where it is anchored to two of them. It is 0 by 0 for the chart of
// a chart sheet and for one in a group of shapes.
func (c *Chart) Size() (width, height drawing.EMU) {
	_, a, n := c.anchor()
	switch {
	case n.IsZero():
		return 0, 0
	case a.Kind != drawing.TwoCellAnchor:
		return a.Extent.CX, a.Extent.CY
	}
	span := func(from, to int, size func(int) int64) (total int64) {
		for n := max(from, 0); n < to && n < MaxRows; n++ {
			total += size(n + 1)
		}
		return total
	}
	to := a.To
	width = drawing.EMU(span(a.From.Column, min(to.Column, MaxColumns), c.s.columnEMU)) + to.ColumnOffset - a.From.ColumnOffset
	height = drawing.EMU(span(a.From.Row, to.Row, c.s.rowEMU)) + to.RowOffset - a.From.RowOffset
	return max(width, 0), max(height, 0)
}

// SetSize resizes the chart, leaving its top-left corner where it is. It fails
// with [diag.ErrInvalid] unless both are positive, and for a chart whose size
// [Chart.Size] does not give.
func (c *Chart) SetSize(width, height drawing.EMU) error {
	x, a, n := c.anchor()
	// A size beyond any sheet would overflow the sums below.
	const most = 1 << 40
	if n.IsZero() || width <= 0 || height <= 0 || width > most || height > most {
		return invalid("xlsx.chart", "a chart over cells takes a positive width and height")
	}
	if a.Kind == drawing.TwoCellAnchor {
		// The far corner, counting the columns and rows the chart covers.
		corner := func(n int, offset, left drawing.EMU, size func(int) int64, limit int) (int, drawing.EMU) {
			left += offset
			for n+1 < limit && int64(left) >= size(n+1) {
				left -= drawing.EMU(size(n + 1))
				n++
			}
			return n, min(left, drawing.EMU(size(n+1)))
		}
		a.To.Column, a.To.ColumnOffset = corner(a.From.Column, a.From.ColumnOffset, width, c.s.columnEMU, MaxColumns)
		a.To.Row, a.To.RowOffset = corner(a.From.Row, a.From.RowOffset, height, c.s.rowEMU, MaxRows)
	} else {
		a.Extent = drawing.Size{CX: width, CY: height}
	}
	if err := drawing.SetSheetAnchor(n, a); err != nil {
		return err
	}
	x.touch()
	return nil
}

// AddChart makes a chart and puts its top-left corner at a cell; it moves and
// sizes with its cells. The series refer to cells with [chart.Ref]; a
// reference without a sheet means this one, and a defined name is replaced by
// what it stands for. The values the cells hold now are kept in the chart, so
// that it shows without a calculation; call [Workbook.Recalculate] first when
// formulas have no values yet. Values given as numbers or texts are written
// into the chart itself.
//
// It fails with [diag.ErrInvalid] for a Spec that describes no chart or a
// reference that names no row or column of cells, and with
// [diag.ErrUnsupported] on a sheet without cells and for the types of extended
// charts.
func (s *Sheet) AddChart(at Ref, spec chart.Spec) (*Chart, error) {
	if s == nil {
		return nil, noSheet()
	}
	data, err := s.wb.marshalChart(s, spec)
	if err != nil {
		return nil, err
	}
	width, height := spec.Width, spec.Height
	if width == 0 {
		width = chartWidth
	}
	if height == 0 {
		height = chartHeight
	}
	part, err := s.addChart(at, width, height, data, spec.Name, spec.Description)
	if err != nil {
		return nil, err
	}
	list, err := s.Charts()
	if err != nil {
		return nil, err
	}
	for _, c := range list {
		if c.part == part {
			return c, nil
		}
	}
	return nil, invalid("xlsx.chart", "the chart could not be added")
}

// AddChartSheet adds a sheet after the last that is filled by one chart. The
// references of its series name their sheets; see [Sheet.AddChart] for the
// rest.
func (w *Workbook) AddChartSheet(name string, spec chart.Spec) (*Chart, error) {
	if err := w.usable(); err != nil {
		return nil, err
	}
	if err := w.checkSheetName(name, nil); err != nil {
		return nil, err
	}
	data, err := w.marshalChart(nil, spec)
	if err != nil {
		return nil, err
	}
	main, rel, spaces := w.space(), nsRel, nsSD
	if w.pkg.Strict() {
		rel, spaces = strictRel, strictSD
	}
	drawingPart, err := w.newPart("drawings/drawing#", ".xml", ctDrawing,
		[]byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`+"\n"+`<xdr:wsDr xmlns:xdr="`+spaces+`"></xdr:wsDr>`))
	if err != nil {
		return nil, err
	}
	sheetPart, err := w.newPart("chartsheets/sheet#", ".xml", ctChartsheet, nil)
	if err != nil {
		return nil, err
	}
	rels, err := sheetPart.Relationships()
	if err != nil {
		return nil, err
	}
	id := rels.Add(relType(w.pkg, relDrawing), drawingPart).ID
	sheetPart.SetData([]byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
		`<chartsheet xmlns="` + main + `" xmlns:r="` + rel + `"><sheetPr/>` +
		`<sheetViews><sheetView workbookViewId="0" zoomToFit="1"/></sheetViews>` +
		`<pageMargins left="0.7" right="0.7" top="0.75" bottom="0.75" header="0.3" footer="0.3"/>` +
		`<drawing r:id="` + id + `"/></chartsheet>`))
	x, err := w.xml(drawingPart)
	if err != nil {
		return nil, err
	}
	part, err := w.frameChart(x, data, spec.Name, spec.Description, func(frame string) string {
		return `<xdr:absoluteAnchor xmlns:xdr="` + spaces + `"><xdr:pos x="0" y="0"/><xdr:ext cx="9296400" cy="6070600"/>` +
			frame + `<xdr:clientData/></xdr:absoluteAnchor>`
	})
	if err != nil {
		return nil, err
	}
	s, err := w.attach(name, sheetPart, relChartsheet)
	if err != nil {
		return nil, err
	}
	s.kind = ChartSheet
	list, err := s.Charts()
	if err != nil {
		return nil, err
	}
	for _, c := range list {
		if c.part == part {
			return c, nil
		}
	}
	return nil, invalid("xlsx.chart", "the chart could not be added")
}

// Charts returns the charts of the sheet in the order of its drawing: those
// lying over its cells, or the one of a chart sheet.
func (s *Sheet) Charts() ([]*Chart, error) {
	if s == nil {
		return nil, noSheet()
	}
	if s.kind == Worksheet {
		if err := s.Load(); err != nil {
			return nil, err
		}
	}
	if s.part == nil {
		return nil, nil
	}
	var out []*Chart
	for _, d := range s.related(relDrawing) {
		x, err := s.wb.xml(d)
		if err != nil {
			return nil, err
		}
		rels, err := d.Relationships()
		if err != nil {
			return nil, err
		}
		for anchor := range x.root().Elements() {
			id, frame := chartFrame(anchor)
			if id == "" {
				continue
			}
			rel, ok := rels.ByID(id)
			if !ok {
				continue
			}
			if part := rels.Part(rel); part != nil {
				out = append(out, &Chart{s: s, drawing: d, part: part, id: id, name: frame})
			}
		}
	}
	return out, nil
}

// Charts returns the charts of every sheet, in the order of the sheets and as
// [Sheet.Charts] has them.
func (w *Workbook) Charts() ([]*Chart, error) {
	if err := w.usable(); err != nil {
		return nil, err
	}
	var out []*Chart
	for s := range w.Sheets() {
		list, err := s.Charts()
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	return out, nil
}

// chartFrame finds the chart an anchor shows: the id of its relationship and
// the name of its frame.
func chartFrame(anchor markup.Node) (id, name string) {
	for n := range anchor.Descendants() {
		switch {
		case n.LocalName() == "cNvPr" && name == "":
			name = attr(n, "name")
		case n.LocalName() == "chart" && (n.Is(nsChart, "chart") || n.Is(nsChartEx, "chart")):
			for a := range n.Attrs() {
				if a.Name.Local == "id" {
					return a.Value, name
				}
			}
		}
	}
	return "", ""
}

func (c *Chart) alive() error {
	if c.s == nil || c.s.wb.pkg.Part(c.part.Name()) != c.part {
		return invalid("xlsx.chart", "the chart has been removed")
	}
	return nil
}

// Read reads the chart as it now stands.
func (c *Chart) Read() (*chart.Chart, error) {
	if err := c.alive(); err != nil {
		return nil, err
	}
	data, err := c.part.Data()
	if err != nil {
		return nil, err
	}
	return chart.Read(data, chart.WithLimits(c.s.wb.lim))
}

// Edit changes the chart through a [chart.Editor]. References given to the
// editor are resolved as [Sheet.AddChart] resolves them. When f fails, or one of
// the editor's methods even if f ignores it, Edit returns the error and the
// chart is left as it was.
//
// It fails with [diag.ErrUnsupported] for an extended chart.
func (c *Chart) Edit(f func(*chart.Editor) error) error {
	if err := c.alive(); err != nil {
		return err
	}
	data, err := c.part.Data()
	if err != nil {
		return err
	}
	host := c.s
	if host.kind != Worksheet {
		host = nil
	}
	e, err := chart.Edit(data, chart.WithLimits(c.s.wb.lim),
		charthook.Cells.(func(func(*chart.Values, bool) error) chart.Option)(func(v *chart.Values, text bool) error {
			return c.s.wb.chartData(host, v, text)
		}))
	if err != nil {
		return err
	}
	if err := f(e); err != nil {
		return err
	}
	if err := e.Err(); err != nil {
		return err
	}
	if e.Changed() {
		c.part.SetData(e.Bytes())
	}
	return nil
}

// Remove takes the chart off its sheet, with the parts only it used. A chart
// sheet goes with its chart.
func (c *Chart) Remove() error {
	if err := c.alive(); err != nil {
		return err
	}
	if c.s.kind == ChartSheet {
		return c.s.wb.RemoveSheet(c.s)
	}
	x, err := c.s.wb.xml(c.drawing)
	if err != nil {
		return err
	}
	shared := false
	var frames []markup.Node
	for anchor := range x.root().Elements() {
		if id, name := chartFrame(anchor); id == c.id {
			if name == c.name && frames == nil {
				frames = append(frames, anchor)
			} else {
				shared = true
			}
		}
	}
	if frames == nil {
		return invalid("xlsx.chart", "the chart has been removed")
	}
	if err := frames[0].Remove(); err != nil {
		return err
	}
	x.touch()
	if !shared {
		rels, err := c.drawing.Relationships()
		if err != nil {
			return err
		}
		rels.Remove(c.id)
		c.s.wb.removeTree(c.part)
	}
	if x.root().FirstElement().IsZero() {
		return c.s.dropDrawing(c.drawing)
	}
	return nil
}

// dropDrawing removes a drawing that holds nothing.
func (s *Sheet) dropDrawing(part *opc.Part) error {
	rels, err := s.part.Relationships()
	if err != nil {
		return err
	}
	for rel := range rels.ByType(relType(s.wb.pkg, relDrawing)) {
		if rels.Part(rel) != part {
			continue
		}
		for _, n := range childrenOf(s.frame.Root(), "drawing") {
			for a := range n.Attrs() {
				if a.Name.Local == "id" && a.Value == rel.ID {
					if err := n.Remove(); err != nil {
						return err
					}
				}
			}
		}
		rels.Remove(rel.ID)
		s.changed()
		s.wb.removeTree(part)
		break
	}
	return nil
}

func childrenOf(n markup.Node, local string) []markup.Node {
	var out []markup.Node
	for c := range n.Elements() {
		if c.LocalName() == local {
			out = append(out, c)
		}
	}
	return out
}

// marshalChart writes the part of a new chart on host, which is nil for a
// chart sheet.
func (w *Workbook) marshalChart(host *Sheet, spec chart.Spec) ([]byte, error) {
	resolve := func(v *chart.Values, text bool) error { return w.chartData(host, v, text) }
	// Copies, so that the caller's Spec keeps its references as written.
	spec.Series = append([]chart.SeriesSpec(nil), spec.Series...)
	if err := resolve(&spec.Categories, false); err != nil {
		return nil, err
	}
	for i := range spec.Series {
		s := &spec.Series[i]
		for _, v := range []*chart.Values{&s.Values, &s.Sizes, &s.Categories, &s.XValues} {
			// Categories and x values may be text.
			if err := resolve(v, false); err != nil {
				return nil, err
			}
		}
		if s.NameRef != "" {
			v := chart.Ref(s.NameRef)
			if err := resolve(&v, true); err != nil {
				return nil, err
			}
			s.NameRef, s.Name = v.Ref, strings.Join(v.Texts, " ")
		}
	}
	if spec.TitleRef != "" {
		v := chart.Ref(spec.TitleRef)
		if err := resolve(&v, true); err != nil {
			return nil, err
		}
		spec.TitleRef, spec.Title = v.Ref, strings.Join(v.Texts, " ")
	}
	var opts []chart.Option
	if w.pkg.Strict() {
		opts = append(opts, chart.AsStrict())
	}
	return chart.Marshal(spec, opts...)
}

// chartData qualifies the reference of v and puts beside it what its cells
// hold: texts when text is asked for or any cell holds text, else numbers.
func (w *Workbook) chartData(host *Sheet, v *chart.Values, text bool) error {
	if v.Ref == "" {
		return nil
	}
	formula, first, err := w.chartReference(host, v.Ref)
	if err != nil {
		return err
	}
	rows, ok := w.RangeValues(formula)
	wrong := func(why string) error {
		return invalid("xlsx.chart-reference", strconv.Quote(v.Ref)+" "+why)
	}
	if !ok {
		return wrong("is not a reference to cells")
	}
	var cells []any
	for _, row := range rows {
		if len(cells)+len(row) > maxChartCells {
			return wrong("has too many cells")
		}
		if len(rows) > 1 && len(row) > 1 && !text {
			return wrong("is not one row or one column")
		}
		cells = append(cells, row...)
	}
	// Whether any cell holds text decides between numbers and names. Where the
	// caller gave texts or numbers, their kind stands.
	words := v.Texts != nil
	if v.Numbers == nil && !words {
		for _, c := range cells {
			if _, ok := c.(string); ok {
				words = true
			}
		}
	}
	out := chart.Values{Ref: formula}
	if text || words {
		out.Texts = make([]string, len(cells))
		for i, c := range cells {
			out.Texts[i] = chartText(c)
		}
	} else {
		out.Numbers = make([]float64, len(cells))
		for i, c := range cells {
			out.Numbers[i] = chartNumber(c)
		}
		if first.ok {
			cell := first.s.CellAt(first.at.Row, first.at.Column)
			if code := cell.Style().NumberFormat; code != "General" {
				out.FormatCode = code
			}
			out.Date = cell.IsDate()
		}
	}
	// A number format given with the reference is the caller's choice.
	if v.FormatCode != "" && out.Numbers != nil {
		out.FormatCode = v.FormatCode
	}
	*v = out
	return nil
}

type firstCell struct {
	s  *Sheet
	at Ref
	ok bool
}

// chartReference writes a reference as charts keep it, with its sheet and
// absolute, and finds its first cell.
func (w *Workbook) chartReference(host *Sheet, ref string) (string, firstCell, error) {
	ref = strings.TrimPrefix(strings.TrimSpace(ref), "=")
	sheetName, area := "", ref
	if i := strings.LastIndexByte(ref, '!'); i >= 0 {
		sheetName, area = ref[:i], ref[i+1:]
		if len(sheetName) > 1 && sheetName[0] == '\'' && sheetName[len(sheetName)-1] == '\'' {
			sheetName = strings.ReplaceAll(sheetName[1:len(sheetName)-1], "''", "'")
		}
	}
	s := host
	if sheetName != "" {
		s = w.Sheet(sheetName)
	}
	if g, err := ParseRange(area); err == nil {
		if s == nil || s.kind != Worksheet {
			return "", firstCell{}, invalid("xlsx.chart-reference", strconv.Quote(ref)+" does not name a worksheet")
		}
		return quoteSheet(s.name) + "!" + absolute(g), firstCell{s, g.From, true}, nil
	}
	// A defined name is replaced by the reference it stands for.
	scope := ""
	if s != nil {
		scope = s.name
	}
	if d, ok := w.LookupName(area, scope); ok {
		formula := strings.TrimPrefix(d.Formula, "=")
		first := firstCell{}
		if node, ok := parseReference(formula); ok {
			if _, isName := node.(*calc.NameNode); !isName {
				if i := strings.LastIndexByte(formula, '!'); i >= 0 {
					if _, f, err := w.chartReference(nil, formula); err == nil {
						first = f
					}
				}
				return formula, first, nil
			}
		}
		return "", firstCell{}, invalid("xlsx.chart-reference", strconv.Quote(ref)+" is a name that does not stand for cells")
	}
	return ref, firstCell{}, nil
}

func chartNumber(v any) float64 {
	switch v := v.(type) {
	case float64:
		return v
	case bool:
		if v {
			return 1
		}
		return 0
	case string:
		// Excel plots text as zero.
		return 0
	}
	return math.NaN()
}

func chartText(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'g', 15, 64)
	case bool:
		return strings.ToUpper(strconv.FormatBool(v))
	case error:
		return v.Error()
	}
	return ""
}
