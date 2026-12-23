package odfchart

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/numfmt"
)

// ---- the table ----

func labelsOf(d *chart.Data) []string {
	if d == nil {
		return nil
	}
	if !d.Numeric {
		return d.Texts
	}
	format := generalFormat
	if f, err := numfmt.Parse(d.FormatCode); err == nil && d.FormatCode != "" {
		format = f
	}
	out := make([]string, len(d.Numbers))
	for i, v := range d.Numbers {
		if !math.IsNaN(v) {
			out[i], _ = format.FormatNumber(v, numfmt.Options{})
		}
	}
	return out
}

func (w *writer) column(label, labelRef string, d *chart.Data) *column {
	c := &column{label: label, labelRef: labelRef}
	if d != nil {
		c.ref = d.Ref
		if d.Numeric {
			c.numbers, c.format = d.Numbers, d.FormatCode
		} else {
			c.strings = d.Texts
		}
	}
	w.columns = append(w.columns, c)
	return c
}

func sameData(c *column, d *chart.Data) bool {
	if c == nil || d == nil || c.ref != d.Ref || c.len() != d.Len() {
		return false
	}
	if d.Numeric {
		return slices.EqualFunc(c.numbers, d.Numbers, func(a, b float64) bool { return a == b || math.IsNaN(a) && math.IsNaN(b) })
	}
	return slices.Equal(c.strings, d.Texts)
}

// table lays the values of the series out in columns, gives each column its
// address and returns the local table with the address of the categories.
func (w *writer) table(series []*plotted) (string, string, bool) {
	var categories *chart.Data
	for _, p := range series {
		if p.s.Categories != nil {
			categories = p.s.Categories
			break
		}
	}
	if categories != nil && len(categories.Levels) > 0 {
		w.lose("chart-categories", "only the innermost level of multi-level categories is kept")
	}
	first := w.column("", "", categories)
	if categories != nil && categories.Numeric {
		first.format = categories.FormatCode
	}
	var x *column
	for _, p := range series {
		if p.g.Type == chart.Scatter || p.g.Type == chart.Bubble {
			if p.s.XValues != nil && !sameData(x, p.s.XValues) {
				x = w.column("", "", p.s.XValues)
			}
			if p.s.XValues != nil {
				p.x = x
			}
		}
		name := ""
		if p.s.HasName {
			name = p.s.Name
		}
		p.values = w.column(name, p.s.NameRef, p.s.Values)
		if p.g.Type == chart.Bubble {
			p.size = w.column("", "", p.s.BubbleSizes)
		}
		for _, e := range p.s.ErrorBars {
			if e.ValueType != "cust" {
				continue
			}
			amounts := func(v []float64) *column {
				if len(v) == 0 {
					return nil
				}
				return w.column("", "", &chart.Data{Numeric: true, Numbers: v})
			}
			if e.Direction == "x" {
				p.xPlus, p.xMinus = append(p.xPlus, amounts(e.Plus)), append(p.xMinus, amounts(e.Minus))
			} else {
				p.plus, p.minus = append(p.plus, amounts(e.Plus)), append(p.minus, amounts(e.Minus))
			}
		}
	}
	rows := 0
	for _, c := range w.columns {
		rows = max(rows, c.len())
	}
	if rows*len(w.columns) > maxCells {
		w.lose("chart-size", "a chart with more data than one table holds is left out")
		return "", "", false
	}
	for i, c := range w.columns {
		letters := columnName(i + 1)
		local := "local-table.$" + letters + "$2"
		if rows > 1 {
			local += ":.$" + letters + "$" + strconv.Itoa(max(c.len(), 1)+1)
		}
		c.address = w.address(c.ref, local)
		c.labelAddress = w.address(c.labelRef, "local-table.$"+letters+"$1")
	}
	var b strings.Builder
	row := func(cells func(*column) string) {
		b.WriteString("<table:table-row>")
		for _, c := range w.columns {
			b.WriteString(cells(c))
		}
		b.WriteString("</table:table-row>")
	}
	b.WriteString(`<table:table table:name="local-table"><table:table-header-columns><table:table-column/></table:table-header-columns>`)
	if n := len(w.columns) - 1; n > 0 {
		b.WriteString(`<table:table-columns><table:table-column table:number-columns-repeated="` + strconv.Itoa(n) + `"/></table:table-columns>`)
	}
	b.WriteString("<table:table-header-rows>")
	row(func(c *column) string { return textCell(c.label) })
	b.WriteString("</table:table-header-rows><table:table-rows>")
	formatted := make([][]string, len(w.columns))
	styles := make([]string, len(w.columns))
	for i, c := range w.columns {
		styles[i] = w.cellStyle(c.format)
		if c.numbers != nil {
			formatted[i] = labelsOf(&chart.Data{Numeric: true, Numbers: c.numbers, FormatCode: c.format})
		}
	}
	for r := range max(rows, 1) {
		b.WriteString("<table:table-row>")
		for i, c := range w.columns {
			switch {
			case r < len(c.strings):
				b.WriteString(textCell(c.strings[r]))
			case r < len(c.numbers) && !math.IsNaN(c.numbers[r]) && !math.IsInf(c.numbers[r], 0):
				b.WriteString(element("table:table-cell", paragraphs(formatted[i][r]), "table:style-name", styles[i],
					"office:value-type", "float", "office:value", num(c.numbers[r])))
			default:
				b.WriteString("<table:table-cell/>")
			}
		}
		b.WriteString("</table:table-row>")
	}
	b.WriteString("</table:table-rows></table:table>")
	categoryAddress := ""
	if categories != nil {
		categoryAddress = first.address
	}
	return b.String(), categoryAddress, true
}

func textCell(s string) string {
	if s == "" {
		return "<table:table-cell/>"
	}
	return `<table:table-cell office:value-type="string">` + paragraphs(s) + "</table:table-cell>"
}

// address is the cell range address of a reference in a hosted chart, else
// local.
func (w *writer) address(ref, local string) string {
	if !w.o.Hosted || ref == "" {
		return local
	}
	a, ok := addressOf(ref)
	if !ok {
		w.lose("chart-links", "a chart that reads a name or several ranges keeps its values but no link to the cells")
		return local
	}
	w.ranges = append(w.ranges, a)
	return a
}

// ---- the plot area ----

type axisSet struct{ x, y, z *chart.Axis }

func (w *writer) axesOf(g *chart.Group) axisSet {
	var s axisSet
	values := g.Type == chart.Scatter || g.Type == chart.Bubble
	for _, id := range g.AxisIDs {
		i := slices.IndexFunc(w.c.Axes, func(a *chart.Axis) bool { return a.ID == id })
		if i < 0 {
			continue
		}
		switch a := w.c.Axes[i]; {
		case a.Kind == "series":
			s.z = a
		case a.Kind != "value" || values && s.x == nil:
			s.x = a
		default:
			s.y = a
		}
	}
	return s
}

func (w *writer) plot(groups []*chart.Group, series []*plotted, categoryAddress string) (string, bool) {
	c := w.c
	main := groups[0]
	var primary, secondary axisSet
	hasSecondary := false
	for _, g := range groups {
		if g.Secondary {
			if !hasSecondary {
				secondary, hasSecondary = w.axesOf(g), true
			}
		} else if primary.x == nil && primary.y == nil {
			primary = w.axesOf(g)
		}
		if g.Type == chart.Bar && main.Type != chart.Bar || g.Type != chart.Bar && main.Type == chart.Bar {
			w.lose("chart-types", "horizontal bars cannot be combined with other chart types")
		}
		if g.Type != main.Type && (circular(g) || circular(main)) {
			w.lose("chart-types", "a pie cannot be combined with other chart types")
		}
		if g.Grouping != main.Grouping && g.Type == main.Type {
			w.lose("chart-grouping", "groups of one chart are stacked alike")
		}
		switch {
		case g.Type == chart.OfPie:
			w.lose("of-pie", "a pie of pie or bar of pie chart is drawn as one pie")
		case g.DropLines:
			w.lose("drop-lines", "drop lines are left out")
		}
		if g.SizeByWidth {
			w.lose("bubble-width", "bubbles sized by width are sized by area")
		}
		if g.BubbleScale != 100 && g.Type == chart.Bubble {
			w.lose("bubble-scale", "the scale of bubbles is left out")
		}
	}

	var attrs []string
	switch main.Grouping {
	case chart.Stacked:
		attrs = append(attrs, "chart:stacked", "true")
	case chart.PercentStacked:
		attrs = append(attrs, "chart:percentage", "true")
	}
	if main.Type == chart.Bar {
		attrs = append(attrs, "chart:vertical", "true")
	}
	if main.ThreeD {
		attrs = append(attrs, "chart:three-dimensional", "true")
		// Columns with an axis of series stand one behind another.
		if main.Type == chart.Surface || main.Type == chart.Column && main.Grouping == chart.Standard && primary.z != nil {
			attrs = append(attrs, "chart:deep", "true")
		}
	}
	switch c.Blanks {
	case chart.BlanksZero:
		attrs = append(attrs, "chart:treat-empty-cells", "use-zero")
	case chart.BlanksSpan:
		attrs = append(attrs, "chart:treat-empty-cells", "ignore")
	default:
		attrs = append(attrs, "chart:treat-empty-cells", "leave-gap")
	}
	if main.SeriesLines && !circular(main) {
		attrs = append(attrs, "chart:connect-bars", "true")
	}
	if circular(main) {
		// The angle counts counterclockwise from three o'clock (20.2).
		attrs = append(attrs, "chart:angle-offset", strconv.Itoa((450-main.FirstSliceAngle)%360))
	}
	if main.Type == chart.Doughnut {
		attrs = append(attrs, "chart:hole-size", strconv.Itoa(main.HoleSize)+"%")
	}
	if main.Type == chart.Stock && main.UpDownBars {
		attrs = append(attrs, "chart:japanese-candle-stick", "true")
	}
	var plotAttrs []string
	region := ""
	if l := c.PlotLayout; l != nil {
		if at := w.position(l); at != nil {
			x, width := l.X.Value, l.Width.Value
			y, height := l.Y.Value, l.Height.Value
			if l.WidthIsRight {
				width -= x
			}
			if l.HeightIsBottom {
				height -= y
			}
			if l.Width.Set && l.Height.Set && width > 0 && height > 0 {
				at = append(at, "svg:width", cm(min(width, 1)*w.o.Width), "svg:height", cm(min(height, 1)*w.o.Height))
				if l.Inner {
					region = element("chart:coordinate-region", "", at...)
				} else {
					plotAttrs = append(plotAttrs, at...)
				}
			}
		}
	}

	if region != "" || plotAttrs != nil {
		attrs = append(attrs, "chart:auto-position", "false", "chart:auto-size", "false")
	}
	plotAttrs = append(plotAttrs, "chart:style-name", w.style(chartProperties(attrs, ""), "", ""))
	var b strings.Builder
	b.WriteString(region)
	if circular(main) {
		hidden := func(attrs ...string) string {
			return w.style(chartProperties(append([]string{"chart:visible", "false"}, attrs...), ""), "", "")
		}
		categories := ""
		if categoryAddress != "" {
			categories = element("chart:categories", "", "table:cell-range-address", categoryAddress)
		}
		b.WriteString(element("chart:axis", categories, "chart:dimension", "x", "chart:name", "primary-x", "chart:style-name", hidden()))
		b.WriteString(element("chart:axis", "", "chart:dimension", "y", "chart:name", "primary-y",
			"chart:style-name", hidden("chart:reverse-direction", "true")))
	} else {
		var bars *chart.Group
		for _, g := range groups {
			if (g.Type == chart.Column || g.Type == chart.Bar) && bars == nil {
				bars = g
			}
		}
		b.WriteString(w.axis("x", "primary-x", primary.x, primary.y, categoryAddress, nil))
		if hasSecondary && secondary.x != nil {
			b.WriteString(w.axis("x", "secondary-x", secondary.x, secondary.y, "", nil))
		}
		b.WriteString(w.axis("y", "primary-y", primary.y, primary.x, "", bars))
		if hasSecondary {
			b.WriteString(w.axis("y", "secondary-y", secondary.y, secondary.x, "", bars))
		}
		if primary.z != nil {
			b.WriteString(w.axis("z", "primary-z", primary.z, primary.y, "", nil))
		}
	}

	if main.Type == chart.Surface {
		w.lose("surface-bands", "the colours of the bands of a surface are not written")
	}
	for i, p := range series {
		b.WriteString(w.series(i, len(series), p))
	}
	if main.Type == chart.Stock {
		marker := func(name string, f *chart.Format, fill string) {
			b.WriteString(element(name, "", "chart:style-name", w.style("", w.graphic(f,
				[]string{"draw:fill", "solid", "draw:fill-color", fill, "draw:stroke", "solid", "svg:stroke-color", "#595959"}), "")))
		}
		marker("chart:stock-gain-marker", main.UpBars, "#ffffff")
		marker("chart:stock-loss-marker", main.DownBars, "#404040")
		line := []string{"draw:stroke", "none"}
		if main.HighLowLines {
			line = []string{"draw:stroke", "solid", "svg:stroke-color", "#404040"}
		}
		var f *chart.Format
		if main.HighLowLines {
			f = main.LineFormat
		}
		b.WriteString(element("chart:stock-range-line", "", "chart:style-name", w.style("", w.graphic(f, line), "")))
	}
	wall := w.graphic(c.PlotFormat, []string{"draw:fill", "none", "draw:stroke", "none"})
	b.WriteString(element("chart:wall", "", "chart:style-name", w.style("", wall, "")))
	return element("chart:plot-area", b.String(), plotAttrs...), true
}

// axis writes one axis; cross is the one it crosses, and bars the group whose
// spacing the value axis carries.
func (w *writer) axis(dimension, name string, a, cross *chart.Axis, categories string, bars *chart.Group) string {
	var attrs []string
	var grids, title string
	var line *chart.Format
	var text *chart.TextFormat
	var dataStyle string
	defaults := []string{"draw:stroke", "solid", "svg:stroke-color", "#bfbfbf"}
	if bars != nil {
		attrs = append(attrs, "chart:gap-width", strconv.Itoa(bars.GapWidth), "chart:overlap", strconv.Itoa(bars.Overlap))
	}
	if a == nil {
		attrs = append(attrs, "chart:visible", "false")
	} else {
		if a.Hidden {
			attrs = append(attrs, "chart:visible", "false")
		}
		if a.Kind == "date" {
			w.lose("date-axes", "a date axis becomes a category axis")
		}
		if a.DisplayUnit != "" {
			w.lose("display-units", "the display unit of an axis is left out")
		}
		if v, ok := a.Min.Get(); ok {
			attrs = append(attrs, "chart:minimum", num(v))
		}
		if v, ok := a.Max.Get(); ok {
			attrs = append(attrs, "chart:maximum", num(v))
		}
		if v, ok := a.MajorUnit.Get(); ok && a.Kind == "value" && v > 0 {
			attrs = append(attrs, "chart:interval-major", num(v))
			if minor, ok := a.MinorUnit.Get(); ok && minor > 0 && minor <= v {
				attrs = append(attrs, "chart:interval-minor-divisor", strconv.Itoa(int(max(1, min(math.Round(v/minor), 1000)))))
			}
		}
		if v, ok := a.LogBase.Get(); ok {
			attrs = append(attrs, "chart:logarithmic", "true")
			if v != 10 {
				w.lose("log-base", "a logarithmic axis has the base ten")
			}
		}
		if a.Reverse {
			attrs = append(attrs, "chart:reverse-direction", "true")
		}
		if a.TickLabelSkip.Or(1) > 1 || a.TickMarkSkip.Or(1) > 1 {
			w.lose("axis-skips", "the spacing of the labels and marks of a category axis is left out")
		}
		for _, m := range []struct{ kind, mark string }{{"major", string(a.MajorTickMark)}, {"minor", string(a.MinorTickMark)}} {
			attrs = append(attrs, "chart:tick-marks-"+m.kind+"-inner", strconv.FormatBool(m.mark == "in" || m.mark == "cross"),
				"chart:tick-marks-"+m.kind+"-outer", strconv.FormatBool(m.mark == "out" || m.mark == "cross"))
		}
		switch a.LabelPosition {
		case "none":
			attrs = append(attrs, "chart:display-label", "false")
		case "low":
			attrs = append(attrs, "chart:display-label", "true", "chart:axis-label-position", "outside-start")
		case "high":
			attrs = append(attrs, "chart:display-label", "true", "chart:axis-label-position", "outside-end")
		default:
			attrs = append(attrs, "chart:display-label", "true")
		}
		// Where this axis crosses the other (20.6).
		position := ""
		switch at, ok := a.CrossesAt.Get(); {
		case ok:
			position = num(at)
		case a.Crosses == "min":
			position = "start"
		case a.Crosses == "max":
			position = "end"
		case a.Crosses == "autoZero":
			position = "0"
			if cross != nil && cross.Kind != "value" {
				position = "start"
			}
		}
		if position != "" {
			attrs = append(attrs, "chart:axis-position", position)
		}
		line, text = a.Format, a.Text
		if v := rotation(a.Text); v != "" {
			attrs = append(attrs, "style:rotation-angle", v)
		}
		dataStyle = w.numberStyle(a.FormatCode)
		attrs = append(attrs, "chart:link-data-style-to-source", strconv.FormatBool(a.SourceLinked || a.FormatCode == ""))
		if t := a.Title; t != nil && t.Text != "" {
			style := w.style("", w.graphic(t.Format, nil), w.text(t.Font))
			if v := rotation(t.Font); v != "" {
				style = w.style(chartProperties([]string{"style:rotation-angle", v}, ""), w.graphic(t.Format, nil), w.text(t.Font))
			}
			title = element("chart:title", paragraph(t.Text), "chart:style-name", style)
		}
		grid := func(class string, f *chart.Format, colour string) {
			style := w.style("", w.graphic(f, []string{"draw:stroke", "solid", "svg:stroke-color", colour}), "")
			grids += element("chart:grid", "", "chart:class", class, "chart:style-name", style)
		}
		if a.MajorGridlines {
			grid("major", a.GridlineFormat, "#d9d9d9")
		}
		if a.MinorGridlines {
			grid("minor", a.MinorGridlineFormat, "#f2f2f2")
		}
	}
	inner := title
	if categories != "" {
		inner += element("chart:categories", "", "table:cell-range-address", categories)
	}
	var styleAttrs []string
	if dataStyle != "" {
		styleAttrs = []string{"style:data-style-name", dataStyle}
	}
	style := w.style(chartProperties(attrs, ""), w.graphic(line, defaults), w.text(text), styleAttrs...)
	return element("chart:axis", inner+grids, "chart:dimension", dimension, "chart:name", name, "chart:style-name", style)
}

// accent is the colour of the index-th series or point that states none.
func (w *writer) accent(index int) string {
	index = max(index, 0)
	c := "#4472c4"
	if colour, _, ok := w.rgb(accentColor(index)); ok {
		c = colour
	}
	return c
}

func symbol(m *chart.Marker, automatic bool) (attrs []string, known bool) {
	name := ""
	if m != nil {
		name = m.Symbol
	}
	switch name {
	case "none":
		return []string{"chart:symbol-type", "none"}, true
	case "", "auto":
		if !automatic && m == nil {
			return []string{"chart:symbol-type", "none"}, true
		}
		attrs, known = []string{"chart:symbol-type", "automatic"}, true
	default:
		odfName := map[string]string{"square": "square", "diamond": "diamond", "triangle": "arrow-up", "circle": "circle",
			"star": "star", "x": "x", "plus": "plus", "dash": "horizontal-bar", "dot": "horizontal-bar"}[name]
		known = odfName != ""
		if !known {
			odfName = "square"
		}
		attrs = []string{"chart:symbol-type", "named-symbol", "chart:symbol-name", odfName}
	}
	if m != nil && m.Size > 0 {
		attrs = append(attrs, "chart:symbol-width", cm(float64(m.Size)), "chart:symbol-height", cm(float64(m.Size)))
	}
	return attrs, known
}

var labelPositions = map[string]string{"ctr": "center", "inEnd": "inside", "inBase": "near-origin", "outEnd": "outside",
	"t": "top", "b": "bottom", "l": "left", "r": "right", "bestFit": "avoid-overlap"}

// labelProperties are the chart properties of data labels and their separator.
func (w *writer) labelProperties(l *chart.Labels) ([]string, string) {
	if l == nil {
		return nil, ""
	}
	on := !l.Deleted
	number := "none"
	switch {
	case on && l.Value && l.Percent:
		number = "value-and-percentage"
	case on && l.Value:
		number = "value"
	case on && l.Percent:
		number = "percentage"
	}
	attrs := []string{"chart:data-label-number", number, "chart:data-label-text", strconv.FormatBool(on && l.Category),
		"chart:data-label-symbol", strconv.FormatBool(on && l.LegendKey)}
	if on && l.SeriesName {
		attrs = append(attrs, "chart:data-label-series", "true")
	}
	if on && l.BubbleSize {
		w.lose("bubble-labels", "labels do not show the sizes of bubbles")
	}
	if p := labelPositions[l.Position]; on && p != "" {
		attrs = append(attrs, "chart:label-position", p)
	}
	separator := ""
	if on {
		separator = l.Separator
	}
	return attrs, separator
}

func (w *writer) series(i, count int, p *plotted) string {
	g, s := p.g, p.s
	line := g.Type == chart.Line || g.Type == chart.Scatter || g.Type == chart.Radar && g.Style != "filled"
	automatic := w.accent(p.index)
	var defaults []string
	switch {
	case g.Type == chart.Surface:
		// The bands of a surface have the colours, not its series.
	case circular(g):
		defaults = []string{"draw:fill", "solid", "draw:fill-color", automatic, "draw:stroke", "solid", "svg:stroke-color", "#ffffff"}
	case g.Type == chart.Stock:
		defaults = []string{"draw:stroke", "solid", "svg:stroke-color", "#404040"}
	case line:
		defaults = []string{"draw:stroke", "solid", "svg:stroke-color", automatic, "svg:stroke-width", cm(2.25), "draw:fill", "solid", "draw:fill-color", automatic}
		if g.Type == chart.Scatter && (g.Style == "marker" || g.Style == "") {
			defaults[1] = "none"
		}
	default:
		defaults = []string{"draw:fill", "solid", "draw:fill-color", automatic, "draw:stroke", "none"}
	}
	var attrs []string
	switch g.Type {
	case chart.Line:
		a, ok := symbol(s.Marker, g.Markers)
		if !g.Markers && (s.Marker == nil || s.Marker.Symbol == "") {
			a = []string{"chart:symbol-type", "none"}
		}
		if !ok {
			w.lose("chart-markers", "a marker OpenDocument does not have is drawn as a square")
		}
		attrs = append(attrs, a...)
	case chart.Scatter, chart.Radar:
		marked := g.Style != "line" && g.Style != "smooth" && g.Style != "standard" && g.Style != "filled"
		a, ok := symbol(s.Marker, marked)
		if !ok {
			w.lose("chart-markers", "a marker OpenDocument does not have is drawn as a square")
		}
		attrs = append(attrs, a...)
	}
	if line && (s.Smooth || g.Type == chart.Scatter && strings.HasPrefix(string(g.Style), "smooth")) {
		attrs = append(attrs, "chart:interpolation", "cubic-spline")
	}
	if s.Explosion > 0 && circular(g) {
		attrs = append(attrs, "chart:pie-offset", strconv.Itoa(s.Explosion))
	}
	if s.InvertIfNegative {
		w.lose("invert-if-negative", "negative values are filled like the others")
	}
	labels := s.Labels
	if labels == nil {
		labels = g.Labels
	}
	labelAttrs, separator := w.labelProperties(labels)
	attrs = append(attrs, labelAttrs...)
	var textFormat *chart.TextFormat
	var styleAttrs []string
	if labels != nil {
		textFormat = labels.Text
		if name := w.numberStyle(labels.FormatCode); name != "" {
			styleAttrs = []string{"style:data-style-name", name}
			attrs = append(attrs, "chart:link-data-style-to-source", "false")
		}
	}
	graphicProps := w.graphic(s.Format, defaults)
	style := w.style(chartProperties(attrs, separator), graphicProps, w.text(textFormat), styleAttrs...)

	var inner strings.Builder
	switch g.Type {
	case chart.Scatter:
		if p.x != nil {
			inner.WriteString(element("chart:domain", "", "table:cell-range-address", p.x.address))
		}
	case chart.Bubble:
		// The first domain is y, the second x, and the values are the sizes
		// (19.597.3).
		inner.WriteString(element("chart:domain", "", "table:cell-range-address", p.values.address))
		if p.x != nil {
			inner.WriteString(element("chart:domain", "", "table:cell-range-address", p.x.address))
		}
	}
	colour := automatic
	if f := s.Format; f != nil && f.HasLine {
		if c, _, none, ok := w.solid(f.Line.Fill); ok && !none {
			colour = c
		}
	}
	for _, t := range s.Trendlines {
		inner.WriteString(w.trendline(t, colour))
	}
	custom := map[string]int{}
	for _, e := range s.ErrorBars {
		inner.WriteString(w.errorBar(p, e, custom))
	}
	inner.WriteString(w.points(p, labels, graphicProps, attrs, separator))

	values := p.values.address
	if g.Type == chart.Bubble && p.size != nil {
		values = p.size.address
	}
	axis := "primary-y"
	if g.Secondary {
		axis = "secondary-y"
	}
	label := ""
	if s.HasName || s.NameRef != "" {
		label = p.values.labelAddress
	}
	// The series of a ring are circles.
	kind := class(g)
	if g.Type == chart.Doughnut {
		kind = "chart:circle"
	}
	return element("chart:series", inner.String(), "chart:class", kind, "chart:attached-axis", axis,
		"chart:style-name", style, "chart:values-cell-range-address", values, "chart:label-cell-address", label)
}

// points writes the data points of a series: runs of plain points and the ones
// that differ.
func (w *writer) points(p *plotted, labels *chart.Labels, graphicProps string, seriesAttrs []string, separator string) string {
	g, s := p.g, p.s
	n := s.Values.Len()
	if n == 0 {
		return ""
	}
	vary := circular(g) || g.VaryColors && len(g.Series) == 1
	own := map[int]*chart.DataPoint{}
	for _, d := range s.Points {
		own[d.Index] = d
	}
	texts := map[int]*chart.PointLabel{}
	if labels != nil {
		for _, l := range labels.Points {
			texts[l.Index] = l
		}
	}
	var b strings.Builder
	run := 0
	flush := func() {
		if run > 0 {
			repeated := ""
			if run > 1 {
				repeated = strconv.Itoa(run)
			}
			b.WriteString(element("chart:data-point", "", "chart:repeated", repeated))
			run = 0
		}
	}
	for i := range n {
		d, l := own[i], texts[i]
		if d == nil && l == nil && !vary || vary && d == nil && l == nil && n > maxParts {
			run++
			continue
		}
		flush()
		var attrs []string
		var format *chart.Format
		var marker []string
		if d != nil {
			format = d.Format
			if v, ok := d.Explosion.Get(); ok && circular(g) {
				attrs = append(attrs, "chart:pie-offset", strconv.Itoa(v))
			}
			if d.Marker != nil {
				marker, _ = symbol(d.Marker, true)
				attrs = append(attrs, marker...)
			}
		}
		separatorOf := ""
		var textFormat *chart.TextFormat
		if l != nil {
			var labelAttrs []string
			labelAttrs, separatorOf = w.labelProperties(&l.Labels)
			attrs = append(attrs, labelAttrs...)
			textFormat = l.Text
		}
		defaults := []string(nil)
		if vary {
			defaults = []string{"draw:fill", "solid", "draw:fill-color", w.accent(i)}
		}
		own := w.graphic(format, defaults)
		inner := ""
		if l != nil && l.Rich != "" && !l.Deleted {
			inner = element("chart:data-label", paragraph(l.Rich))
		}
		style := ""
		if len(attrs) > 0 || own != "" || textFormat != nil {
			style = w.style(chartProperties(attrs, separatorOf), own, w.text(textFormat))
		}
		b.WriteString(element("chart:data-point", inner, "chart:style-name", style))
	}
	flush()
	return b.String()
}

// The most points that get a colour of their own.
const maxParts = 4096

func (w *writer) trendline(t *chart.Trendline, colour string) string {
	kind := map[string]string{"linear": "linear", "log": "logarithmic", "exp": "exponential", "power": "power",
		"poly": "polynomial", "movingAvg": "moving-average"}[t.Type]
	if kind == "" {
		w.lose("trendlines", "a trend line of an unknown type is left out")
		return ""
	}
	attrs := []string{"chart:regression-type", kind, "chart:regression-name", t.Name}
	switch t.Type {
	case "poly":
		attrs = append(attrs, "chart:regression-max-degree", strconv.Itoa(t.Order))
	case "movingAvg":
		attrs = append(attrs, "chart:regression-period", strconv.Itoa(t.Period))
	}
	if t.Forward != 0 {
		attrs = append(attrs, "loext:regression-extrapolate-forward", num(t.Forward))
	}
	if t.Backward != 0 {
		attrs = append(attrs, "loext:regression-extrapolate-backward", num(t.Backward))
	}
	if v, ok := t.Intercept.Get(); ok {
		attrs = append(attrs, "chart:regression-force-intercept", "true", "chart:regression-intercept-value", num(v))
	}
	equation := ""
	if t.ShowEquation || t.ShowRSquared {
		equation = element("chart:equation", "", "chart:display-equation", strconv.FormatBool(t.ShowEquation),
			"chart:display-r-square", strconv.FormatBool(t.ShowRSquared))
	}
	// A trend line that says nothing is dotted in the colour of its series.
	graphicProps := w.graphic(t.Format, []string{"draw:stroke", "dash", "draw:stroke-dash", w.dash("sysDot"),
		"svg:stroke-color", colour, "svg:stroke-width", cm(1.5)})
	return element("chart:regression-curve", equation, "chart:style-name", w.style(chartProperties(attrs, ""), graphicProps, ""))
}

func (w *writer) errorBar(p *plotted, e *chart.ErrorBars, custom map[string]int) string {
	dimension := "y"
	if e.Direction == "x" {
		dimension = "x"
	}
	attrs := []string{"chart:error-upper-indicator", strconv.FormatBool(e.BarType != "minus"),
		"chart:error-lower-indicator", strconv.FormatBool(e.BarType != "plus")}
	switch e.ValueType {
	case "fixedVal":
		attrs = append(attrs, "chart:error-category", "constant", "chart:error-upper-limit", num(e.Value), "chart:error-lower-limit", num(e.Value))
	case "percentage":
		attrs = append(attrs, "chart:error-category", "percentage", "chart:error-percentage", num(e.Value))
	case "stdDev":
		attrs = append(attrs, "chart:error-category", "standard-deviation")
		if e.Value != 1 {
			w.lose("error-bars", "error bars of several standard deviations show one")
		}
	case "stdErr":
		attrs = append(attrs, "chart:error-category", "standard-error")
	case "cust":
		attrs = append(attrs, "chart:error-category", "cell-range")
		plus, minus := p.plus, p.minus
		if dimension == "x" {
			plus, minus = p.xPlus, p.xMinus
		}
		i := custom[dimension]
		custom[dimension] = i + 1
		if i < len(plus) && plus[i] != nil {
			attrs = append(attrs, "chart:error-upper-range", plus[i].address)
		}
		if i < len(minus) && minus[i] != nil {
			attrs = append(attrs, "chart:error-lower-range", minus[i].address)
		}
	default:
		w.lose("error-bars", "error bars of an unknown kind are left out")
		return ""
	}
	if !e.EndCap {
		w.lose("error-bar-caps", "error bars have end caps")
	}
	graphicProps := w.graphic(e.Format, []string{"draw:stroke", "solid", "svg:stroke-color", "#595959"})
	return element("chart:error-indicator", "", "chart:dimension", dimension,
		"chart:style-name", w.style(chartProperties(attrs, ""), graphicProps, ""))
}
