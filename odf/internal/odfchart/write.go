// Package odfchart converts between the chart parts of ECMA-376 Part 1, 21.2
// and the chart documents of OpenDocument 1.3 Part 3, chapter 11.
package odfchart

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/internal/numstyle"
	"recursiveai.org/go/onedocument/odf/internal/odftext"
)

// MediaType is the media type of a chart document.
const MediaType = "application/vnd.oasis.opendocument.chart"

// Loss is one thing a conversion did not carry over.
type Loss struct{ Code, Message string }

type losses struct {
	list []Loss
	said map[string]bool
}

func (l *losses) lose(code, message string) {
	if l.said == nil {
		l.said = map[string]bool{}
	}
	if !l.said[code] {
		l.said[code] = true
		l.list = append(l.list, Loss{code, message})
	}
}

// Options say how a chart object is written.
type Options struct {
	// Width and Height are the size of the frame in points.
	Width, Height float64
	// Hosted reports that the document holding the chart has the cells the
	// chart refers to, as a spreadsheet does.
	Hosted bool
}

// Object is a chart document.
type Object struct {
	Content, Styles []byte
	// Ranges are the cell ranges of the host document the chart reads.
	Ranges []string
}

// nsLOExt holds what LibreOffice reads and OpenDocument 1.3 has no name for.
const nsLOExt = "urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0"

// The most cells the table of one chart may hold.
const maxCells = 1 << 21

var generalFormat, _ = numfmt.Parse("General")

func escape(s string) string { return odftext.Escape(s) }

func num(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

func cm(points float64) string {
	return strconv.FormatFloat(math.Round(points*2.54/72*1000)/1000, 'f', -1, 64) + "cm"
}

// element writes an element; an attribute without a value is left out.
func element(name, inner string, attrs ...string) string {
	var b strings.Builder
	b.WriteString("<" + name)
	for i := 0; i+1 < len(attrs); i += 2 {
		if attrs[i+1] != "" {
			b.WriteString(" " + attrs[i] + `="` + escape(attrs[i+1]) + `"`)
		}
	}
	if inner == "" {
		b.WriteString("/>")
	} else {
		b.WriteString(">" + inner + "</" + name + ">")
	}
	return b.String()
}

// paragraph is a text of one paragraph, as titles and labels take only one.
func paragraph(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = escape(l)
	}
	return "<text:p>" + strings.Join(lines, "<text:line-break/>") + "</text:p>"
}

func paragraphs(s string) string {
	var b strings.Builder
	for line := range strings.SplitSeq(s, "\n") {
		b.WriteString("<text:p>" + escape(line) + "</text:p>")
	}
	return b.String()
}

// column is a column of the table of a chart.
type column struct {
	label    string
	labelRef string
	ref      string
	numbers  []float64
	strings  []string
	format   string

	address, labelAddress string
}

func (c *column) len() int { return max(len(c.numbers), len(c.strings)) }

type writer struct {
	losses
	c *chart.Chart
	o Options

	auto    strings.Builder
	data    strings.Builder // number styles
	common  strings.Builder // styles.xml: dashes
	styles  map[string]string
	formats map[string]string
	dashes  map[string]string

	columns []*column
	ranges  []string
}

// Write converts a chart to a chart document. A chart that has no counterpart
// gives a nil Object; the losses say why.
func Write(c *chart.Chart, o Options) (*Object, []Loss) {
	w := &writer{c: c, o: o, styles: map[string]string{}, formats: map[string]string{}, dashes: map[string]string{}}
	if w.o.Width <= 0 || w.o.Height <= 0 {
		w.o.Width, w.o.Height = 360, 216
	}
	body, ok := w.chart()
	if !ok {
		return nil, w.list
	}
	root := func(kind, inner string) []byte {
		return []byte(`<?xml version="1.0" encoding="UTF-8"?>` + "\n<office:" + kind + odf.Declarations() +
			` xmlns:chart="` + odf.NSChart + `" xmlns:loext="` + nsLOExt + `" office:version="1.3">` + inner + "</office:" + kind + ">")
	}
	return &Object{
		Content: root("document-content", "<office:automatic-styles>"+w.data.String()+w.auto.String()+
			"</office:automatic-styles><office:body><office:chart>"+body+"</office:chart></office:body>"),
		Styles: root("document-styles", "<office:styles>"+w.common.String()+"</office:styles>"),
		Ranges: w.ranges,
	}, w.list
}

var classes = map[chart.Type]string{
	chart.Bar: "bar", chart.Column: "bar", chart.Line: "line", chart.Area: "area", chart.Pie: "circle",
	chart.OfPie: "circle", chart.Doughnut: "ring", chart.Scatter: "scatter", chart.Bubble: "bubble",
	chart.Radar: "radar", chart.Stock: "stock", chart.Surface: "surface",
}

func class(g *chart.Group) string {
	c := classes[g.Type]
	if g.Type == chart.Radar && g.Style == "filled" {
		c = "filled-radar"
	}
	return "chart:" + c
}

func circular(g *chart.Group) bool {
	return g.Type == chart.Pie || g.Type == chart.Doughnut || g.Type == chart.OfPie
}

type plotted struct {
	g               *chart.Group
	s               *chart.Series
	x, values, size *column
	plus, minus     []*column
	xPlus, xMinus   []*column
	index           int
}

func (w *writer) chart() (string, bool) {
	c := w.c
	if c.Extended {
		w.lose("chart-types", "a chart of a kind OpenDocument does not have, such as a waterfall or a treemap, is left out")
		return "", false
	}
	var groups []*chart.Group
	for _, g := range c.Groups {
		if classes[g.Type] == "" {
			w.lose("chart-types", "a chart type OpenDocument does not have is left out")
			continue
		}
		if len(g.Series) > 0 {
			groups = append(groups, g)
		}
	}
	if len(groups) == 0 {
		w.lose("empty-charts", "a chart without series is left out")
		return "", false
	}
	if c.DataTable {
		w.lose("chart-data-tables", "the data table below a chart is left out")
	}
	var series []*plotted
	for _, g := range groups {
		list := slices.Clone(g.Series)
		slices.SortStableFunc(list, func(a, b *chart.Series) int { return a.Order - b.Order })
		if g.Type == chart.Stock {
			// OpenDocument orders a stock chart open, low, high, close (19.15);
			// SpreadsheetML open, high, low, close.
			switch len(list) {
			case 3:
				list = []*chart.Series{list[1], list[0], list[2]}
			case 4:
				list = []*chart.Series{list[0], list[2], list[1], list[3]}
			default:
				w.lose("stock-series", "a stock chart without three or four series is plotted as its series stand")
			}
		}
		for _, s := range list {
			series = append(series, &plotted{g: g, s: s, index: s.Index})
		}
	}
	if groups[0].Type == chart.Surface && len(groups) > 1 {
		w.lose("chart-types", "what a surface chart is combined with is left out")
		series = slices.DeleteFunc(series, func(p *plotted) bool { return p.g.Type != chart.Surface })
	}
	table, categoryAddress, ok := w.table(series)
	if !ok {
		return "", false
	}

	var b strings.Builder
	title := ""
	if t := c.Title; t != nil {
		title = t.Text
		if title == "" && !c.AutoTitleDeleted && len(series) == 1 {
			title = series[0].s.Name
		}
		if title != "" {
			if t.Overlay {
				w.lose("overlays", "a title or legend laid over the plot takes room of its own")
			}
			attrs := w.position(t.Layout)
			attrs = append(attrs, "chart:style-name", w.style(manual(attrs), w.graphic(t.Format, nil), w.text(t.Font)))
			b.WriteString(element("chart:title", paragraph(title), attrs...))
		}
	}
	if l := c.Legend; l != nil {
		position := map[string]string{"left": "start", "top": "top", "bottom": "bottom", "topRight": "top-end"}[string(l.Position)]
		if position == "" {
			position = "end"
		}
		if l.Overlay {
			w.lose("overlays", "a title or legend laid over the plot takes room of its own")
		}
		if len(l.DeletedEntries) > 0 {
			w.lose("legend-entries", "legend entries that were removed are shown")
		}
		attrs := w.position(l.Layout)
		attrs = append(attrs, "chart:legend-position", position,
			"chart:style-name", w.style(manual(attrs), w.graphic(l.Format, nil), w.text(l.Text)))
		b.WriteString(element("chart:legend", "", attrs...))
	}
	plot, ok := w.plot(groups, series, categoryAddress)
	if !ok {
		return "", false
	}
	b.WriteString(plot)
	b.WriteString(table)
	area := w.graphic(c.AreaFormat, []string{"draw:fill", "solid", "draw:fill-color", "#ffffff",
		"draw:stroke", "solid", "svg:stroke-color", "#d9d9d9"})
	// A chart that reads the cells of the document links to it (11.1).
	href, linkType := "", ""
	if len(w.ranges) > 0 {
		href, linkType = "..", "simple"
	}
	return element("chart:chart", b.String(), "xlink:href", href, "xlink:type", linkType, "chart:class", class(groups[0]), "svg:width", cm(w.o.Width),
		"svg:height", cm(w.o.Height), "chart:style-name", w.style("", area, w.text(nil))), true
}

// position is the svg:x and svg:y of a part placed by hand.
func (w *writer) position(l *chart.ManualLayout) []string {
	if l == nil {
		return nil
	}
	x, okX := l.X.Get()
	y, okY := l.Y.Get()
	if !okX || !okY || l.XFactor || l.YFactor {
		if okX || okY {
			w.lose("chart-positions", "a part of a chart moved by hand is placed automatically")
		}
		return nil
	}
	clamp := func(v float64) float64 { return max(0, min(v, 1)) }
	return []string{"svg:x", cm(clamp(x) * w.o.Width), "svg:y", cm(clamp(y) * w.o.Height)}
}

// manual marks the style of a part that has a position of its own.
func manual(position []string) string {
	if len(position) == 0 {
		return ""
	}
	return chartProperties([]string{"chart:auto-position", "false"}, "")
}

// ---- styles ----

// style adds an automatic chart style and returns its name.
func (w *writer) style(chartProps, graphicProps, textProps string, attrs ...string) string {
	inner := chartProps + graphicProps + textProps
	key := strings.Join(attrs, "\x00") + "\x00" + inner
	if name, ok := w.styles[key]; ok {
		return name
	}
	name := "ch" + strconv.Itoa(len(w.styles)+1)
	w.styles[key] = name
	w.auto.WriteString(element("style:style", inner, append([]string{"style:name", name, "style:family", "chart"}, attrs...)...))
	return name
}

func properties(name string, attrs []string) string {
	s := element(name, "", attrs...)
	if s == "<"+name+"/>" {
		return ""
	}
	return s
}

func chartProperties(attrs []string, separator string) string {
	if separator != "" {
		return element("style:chart-properties", "<chart:label-separator>"+paragraph(separator)+"</chart:label-separator>", attrs...)
	}
	return properties("style:chart-properties", attrs)
}

func (w *writer) rgb(c drawing.Color) (string, float64, bool) {
	if !c.IsSet() {
		return "", 1, false
	}
	v, ok := w.c.Color(c)
	if !ok {
		return "", 1, false
	}
	return fmt.Sprintf("#%02x%02x%02x", v.R, v.G, v.B), float64(v.A) / 255, true
}

// solid is the one colour that stands for a fill; ok is false for a fill that
// says nothing and none true for one that paints nothing.
func (w *writer) solid(f drawing.Fill) (colour string, alpha float64, none, ok bool) {
	switch f.Kind {
	case drawing.NoFill:
		return "", 0, true, true
	case drawing.SolidFill:
		colour, alpha, ok = w.rgb(f.Color)
		return colour, alpha, false, ok
	case drawing.GradientFill:
		if f.Gradient != nil && len(f.Gradient.Stops) > 0 {
			w.lose("chart-fills", "a gradient or pattern of a chart is painted as one colour")
			colour, alpha, ok = w.rgb(f.Gradient.Stops[0].Color)
			return colour, alpha, false, ok
		}
	case drawing.PatternFill:
		if f.Pattern != nil {
			w.lose("chart-fills", "a gradient or pattern of a chart is painted as one colour")
			colour, alpha, ok = w.rgb(f.Pattern.Foreground)
			return colour, alpha, false, ok
		}
	case drawing.PictureFill:
		w.lose("chart-picture-fills", "a picture filling part of a chart is left out")
	}
	return "", 1, false, false
}

func percentOf(v float64) string { return strconv.Itoa(int(math.Round(v*100))) + "%" }

// graphic is the style:graphic-properties of a format over the defaults, which
// are attribute pairs.
func (w *writer) graphic(f *chart.Format, defaults []string) string {
	set := map[string]string{}
	var order []string
	put := func(k, v string) {
		if _, ok := set[k]; !ok {
			order = append(order, k)
		}
		set[k] = v
	}
	for i := 0; i+1 < len(defaults); i += 2 {
		put(defaults[i], defaults[i+1])
	}
	if f != nil {
		colour, alpha, none, ok := w.solid(f.Fill)
		switch {
		case none:
			put("draw:fill", "none")
		case ok:
			put("draw:fill", "solid")
			put("draw:fill-color", colour)
			if alpha < 1 {
				put("draw:opacity", percentOf(alpha))
			}
		}
		if f.HasLine {
			colour, alpha, none, ok := w.solid(f.Line.Fill)
			switch {
			case none:
				put("draw:stroke", "none")
			case ok:
				put("draw:stroke", "solid")
				put("svg:stroke-color", colour)
				if alpha < 1 {
					put("svg:stroke-opacity", percentOf(alpha))
				}
			}
			width, hasWidth := f.Line.Width.Get()
			if hasWidth {
				put("svg:stroke-width", cm(float64(width)/12700))
			}
			if dash := f.Line.Dash.Or("solid"); dash != "solid" && set["draw:stroke"] != "none" {
				put("draw:stroke", "dash")
				put("draw:stroke-dash", w.dash(dash))
			} else if len(f.Line.CustomDash) > 0 {
				w.lose("chart-dashes", "a dash pattern of its own is drawn solid")
			}
		}
	}
	attrs := make([]string, 0, 2*len(order))
	for _, k := range order {
		attrs = append(attrs, k, set[k])
	}
	return properties("style:graphic-properties", attrs)
}

// The preset dashes of ECMA-376 Part 1, 20.1.10.48: dots and dashes, their
// lengths and the gap in widths of the line.
var presetDashes = map[string]struct {
	dots, dotLength, dashes, dashLength, gap int
}{
	"dot": {1, 1, 0, 0, 3}, "dash": {1, 4, 0, 0, 3}, "lgDash": {1, 8, 0, 0, 3}, "dashDot": {1, 4, 1, 1, 3},
	"lgDashDot": {1, 8, 1, 1, 3}, "lgDashDotDot": {1, 8, 2, 1, 3}, "sysDash": {1, 3, 0, 0, 1},
	"sysDot": {1, 1, 0, 0, 1}, "sysDashDot": {1, 3, 1, 1, 1}, "sysDashDotDot": {1, 3, 2, 1, 1},
}

func (w *writer) dash(preset string) string {
	d, ok := presetDashes[preset]
	if !ok {
		preset, d = "dash", presetDashes["dash"]
	}
	if name, ok := w.dashes[preset]; ok {
		return name
	}
	w.dashes[preset] = preset
	of := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n*100) + "%"
	}
	count := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	w.common.WriteString(element("draw:stroke-dash", "", "draw:name", preset, "draw:style", "rect",
		"draw:dots1", count(d.dots), "draw:dots1-length", of(d.dotLength), "draw:dots2", count(d.dashes),
		"draw:dots2-length", of(d.dashLength), "draw:distance", of(d.gap)))
	return preset
}

// text is the style:text-properties of the formatting of a part over that of
// the chart.
func (w *writer) text(t *chart.TextFormat) string {
	var merged chart.TextFormat
	for _, f := range []*chart.TextFormat{w.c.Text, t} {
		if f == nil {
			continue
		}
		if f.Size.IsSet() {
			merged.Size = f.Size
		}
		if f.Bold.IsSet() {
			merged.Bold = f.Bold
		}
		if f.Italic.IsSet() {
			merged.Italic = f.Italic
		}
		if f.Color.IsSet() {
			merged.Color = f.Color
		}
		if f.Font != "" {
			merged.Font = f.Font
		}
	}
	var attrs []string
	if colour, _, ok := w.rgb(merged.Color); ok {
		attrs = append(attrs, "fo:color", colour)
	}
	if v, ok := merged.Size.Get(); ok {
		attrs = append(attrs, "fo:font-size", num(v)+"pt")
	}
	if v, ok := merged.Bold.Get(); ok && v {
		attrs = append(attrs, "fo:font-weight", "bold")
	}
	if v, ok := merged.Italic.Get(); ok && v {
		attrs = append(attrs, "fo:font-style", "italic")
	}
	if merged.Font != "" && !strings.HasPrefix(merged.Font, "+") {
		attrs = append(attrs, "fo:font-family", merged.Font)
	}
	return properties("style:text-properties", attrs)
}

// rotation turns a clockwise DrawingML angle into the counterclockwise degrees
// of style:rotation-angle.
func rotation(t *chart.TextFormat) string {
	if t == nil {
		return ""
	}
	v, ok := t.Rotation.Get()
	if !ok {
		return ""
	}
	return num(math.Mod(360-float64(v)/60000, 360))
}

// cellStyle returns the style of a cell of the table that shows its number
// with a format code, "" for the general format.
func (w *writer) cellStyle(code string) string {
	data := w.numberStyle(code)
	if data == "" {
		return ""
	}
	name := "ce" + data
	if _, ok := w.styles[name]; !ok {
		w.styles[name] = name
		w.auto.WriteString(element("style:style", "", "style:name", name, "style:family", "table-cell", "style:data-style-name", data))
	}
	return name
}

// numberStyle returns the name of the data style of a format code.
func (w *writer) numberStyle(code string) string {
	if code == "" || code == "General" {
		return ""
	}
	if name, ok := w.formats[code]; ok {
		return name
	}
	name := "N" + strconv.Itoa(len(w.formats)+1)
	xml, exact := numstyle.Styles(name, code)
	if xml == "" {
		name = ""
	}
	if !exact {
		w.lose("number-formats", "a number format of a chart is written without all that it says")
	}
	w.data.WriteString(xml)
	w.formats[code] = name
	return name
}
