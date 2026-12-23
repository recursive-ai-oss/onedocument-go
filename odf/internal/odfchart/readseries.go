package odfchart

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
)

var labelNames = map[string]string{"center": "ctr", "inside": "inEnd", "near-origin": "inBase", "outside": "outEnd",
	"top": "t", "bottom": "b", "left": "l", "right": "r", "avoid-overlap": "bestFit"}

// positionAllowed reports the label positions Office takes for a chart type.
func positionAllowed(class string, stacked bool, position string) bool {
	switch class {
	case "bar":
		return position == "ctr" || position == "inEnd" || position == "inBase" || position == "outEnd" && !stacked
	case "line", "scatter", "bubble":
		return position == "t" || position == "b" || position == "l" || position == "r" || position == "ctr"
	case "circle":
		return position == "bestFit" || position == "ctr" || position == "inEnd" || position == "outEnd"
	}
	return false
}

// labelBody is what follows the index of a c:dLbl, or the settings of a
// c:dLbls; "" when the style says nothing about labels.
func (r *reader) labelBody(l look, class string, stacked bool, rich string) string {
	number := l.chart["data-label-number"]
	_, hasText := l.chart["data-label-text"]
	if number == "" && !hasText && rich == "" {
		return ""
	}
	value := number == "value" || number == "value-and-percentage"
	percent := number == "percentage" || number == "value-and-percentage"
	category := l.chart["data-label-text"] == "true"
	key := l.chart["data-label-symbol"] == "true"
	name := l.chart["data-label-series"] == "true"
	if !value && !percent && !category && !name && rich == "" {
		return flag("delete", true)
	}
	var b strings.Builder
	if rich != "" {
		var paragraphs strings.Builder
		for line := range strings.SplitSeq(rich, "\n") {
			paragraphs.WriteString(tag("a:p", tag("a:r", `<a:rPr lang="en-US"/>`, tag("a:t", escape(line)))))
		}
		b.WriteString(tag("c:tx", tag("c:rich", "<a:bodyPr/><a:lstStyle/>", paragraphs.String())))
	}
	if l.number != "" && l.chart["link-data-style-to-source"] != "true" {
		if code := r.d.numbers.Code(l.number); code != "" {
			b.WriteString(`<c:numFmt formatCode="` + escape(code) + `" sourceLinked="0"/>`)
		}
	}
	if rich == "" {
		b.WriteString(textShape(l))
	}
	if p := labelNames[l.chart["label-position"]]; p != "" && positionAllowed(class, stacked, p) {
		b.WriteString(val("dLblPos", p))
	}
	b.WriteString(flag("showLegendKey", key) + flag("showVal", value) + flag("showCatName", category) +
		flag("showSerName", name) + flag("showPercent", percent) + flag("showBubbleSize", false))
	if l.separator != "" {
		b.WriteString(tag("c:separator", escape(l.separator)))
	}
	return b.String()
}

var symbolNames = map[string]string{"square": "square", "diamond": "diamond", "arrow-down": "triangle", "arrow-up": "triangle",
	"arrow-right": "triangle", "arrow-left": "triangle", "circle": "circle", "star": "star", "x": "x", "plus": "plus",
	"asterisk": "star", "horizontal-bar": "dash"}

// marker is the c:marker of a series or point, "" when its style says nothing.
func (r *reader) marker(l look, fill string) string {
	symbol := ""
	switch l.chart["symbol-type"] {
	case "none":
		return tag("c:marker", val("symbol", "none"))
	case "named-symbol":
		symbol = symbolNames[l.chart["symbol-name"]]
		if symbol == "" {
			symbol = "square"
			r.lose("chart-markers", "a marker the Office formats do not have is drawn as a square")
		}
	case "image":
		symbol = "square"
		r.lose("chart-markers", "a marker the Office formats do not have is drawn as a square")
	case "automatic":
	default:
		return ""
	}
	out := ""
	if symbol != "" {
		out = val("symbol", symbol)
	}
	if v, ok := length(l.chart["symbol-width"]); ok && v > 0 {
		out += val("size", strconv.Itoa(int(math.Round(max(2, min(v, 72))))))
	}
	if fill != "" {
		out += shape(fill, tag("a:ln", fill))
	}
	return tag("c:marker", out)
}

func (r *reader) trendlines(s *readSeries) string {
	var b strings.Builder
	count := 0
	for n := range s.n.Elements() {
		switch {
		case n.Is(odf.NSChart, "mean-value"):
			r.lose("mean-value-lines", "a mean value line is left out")
		case n.Is(odf.NSChart, "regression-curve") && count < 16:
			count++
			l := r.d.look(n)
			p := l.chart
			kind := map[string]string{"linear": "linear", "logarithmic": "log", "exponential": "exp", "power": "power",
				"polynomial": "poly", "moving-average": "movingAvg"}[p["regression-type"]]
			if kind == "" {
				if p["regression-type"] != "none" && p["regression-type"] != "" {
					r.lose("trendlines", "a trend line of an unknown type is left out")
				}
				continue
			}
			out := ""
			if name := p["regression-name"]; name != "" {
				out = tag("c:name", escape(name))
			}
			out += shape("", r.line(l.graphic)) + val("trendlineType", kind)
			integer := func(local, attribute string, lo, hi int) {
				if v, err := strconv.Atoi(p[attribute]); err == nil {
					out += val(local, strconv.Itoa(max(lo, min(v, hi))))
				}
			}
			switch kind {
			case "poly":
				integer("order", "regression-max-degree", 2, 6)
			case "movingAvg":
				integer("period", "regression-period", 2, 255)
			}
			float := func(local, attribute string) {
				if v, ok := percentage(p[attribute]); ok && v != 0 {
					out += val(local, num(v))
				}
			}
			float("forward", "regression-extrapolate-forward")
			float("backward", "regression-extrapolate-backward")
			if p["regression-force-intercept"] == "true" {
				if v, ok := percentage(p["regression-intercept-value"]); ok {
					out += val("intercept", num(v))
				}
			}
			equation := n.Child(odf.NSChart, "equation")
			out += flag("dispRSqr", attr(equation, odf.NSChart, "display-r-square") == "true") +
				flag("dispEq", attr(equation, odf.NSChart, "display-equation") == "true")
			b.WriteString(tag("c:trendline", out))
		}
	}
	return b.String()
}

func (r *reader) errorBars(s *readSeries, most int, both bool) string {
	var b strings.Builder
	count := 0
	for n := range s.n.Elements() {
		if !n.Is(odf.NSChart, "error-indicator") {
			continue
		}
		l := r.d.look(n)
		p := l.chart
		dimension := attr(n, odf.NSChart, "dimension")
		if dimension != "x" {
			dimension = "y"
		}
		if count >= most || dimension == "x" && !both {
			r.lose("error-bars", "error bars the chart type does not take are left out")
			continue
		}
		plus, minus := p["error-upper-indicator"] == "true", p["error-lower-indicator"] == "true"
		kind := "both"
		switch {
		case plus && !minus:
			kind = "plus"
		case minus && !plus:
			kind = "minus"
		case !plus && !minus:
			continue
		}
		number := func(attribute string) string {
			v, ok := percentage(p[attribute])
			if !ok {
				v = 0
			}
			return num(v)
		}
		var valueType, amounts, value string
		switch p["error-category"] {
		case "constant":
			valueType, value = "fixedVal", number("error-upper-limit")
			if kind == "minus" {
				value = number("error-lower-limit")
			} else if kind == "both" && value != number("error-lower-limit") {
				r.lose("error-bars", "error bars of two sizes are drawn with the upper one")
			}
		case "percentage":
			valueType, value = "percentage", number("error-percentage")
		case "standard-deviation":
			valueType, value = "stdDev", "1"
		case "standard-error":
			valueType = "stdErr"
		case "cell-range":
			valueType = "cust"
			for _, side := range [...]struct{ local, attribute string }{{"plus", "error-upper-range"}, {"minus", "error-lower-range"}} {
				if address := p[side.attribute]; address != "" {
					amounts += numberData(side.local, r.within(r.resolve(address, r.next+1, 2)))
				}
			}
		case "none", "":
			continue
		default:
			r.lose("error-bars", "error bars of a kind the Office formats do not have are left out")
			continue
		}
		count++
		out := val("errDir", dimension) + val("errBarType", kind) + val("errValType", valueType) + flag("noEndCap", false) + amounts
		if value != "" {
			out += val("val", value)
		}
		b.WriteString(tag("c:errBars", out, shape("", r.line(l.graphic))))
	}
	return b.String()
}

// series writes one c:ser.
func (r *reader) series(s *readSeries, plot look, cats data) string {
	class := s.class
	stacked := plot.chart["stacked"] == "true" || plot.chart["percentage"] == "true"
	line := class == "line" || class == "scatter" || class == "radar"
	var b strings.Builder
	b.WriteString(val("idx", strconv.Itoa(s.index)) + val("order", strconv.Itoa(s.index)))
	if s.name.ref != "" {
		b.WriteString(tag("c:tx", textReference(r.within(s.name))))
	}
	fill, stroke := r.fill(s.l.graphic), r.line(s.l.graphic)
	switch {
	case class == "stock":
		if s.l.graphic["stroke"] != "none" {
			stroke = tag("a:ln", "<a:noFill/>")
		}
		b.WriteString(shape("", stroke))
	case line:
		b.WriteString(shape("", stroke))
	default:
		b.WriteString(shape(fill, stroke))
	}
	setting := func(name string) string {
		if v, ok := s.l.chart[name]; ok {
			return v
		}
		return plot.chart[name]
	}
	switch class {
	case "line", "scatter", "radar", "stock":
		l := s.l
		if _, ok := l.chart["symbol-type"]; !ok {
			l.chart["symbol-type"] = setting("symbol-type")
		}
		markerFill := fill
		if markerFill == "<a:noFill/>" {
			markerFill = ""
		}
		marker := r.marker(l, markerFill)
		if class == "stock" || marker == "" {
			marker = tag("c:marker", val("symbol", "none"))
		}
		b.WriteString(marker)
	case "bar", "bubble":
		b.WriteString(flag("invertIfNegative", false))
	case "circle", "ring":
		if v, ok := percentage(s.l.chart["pie-offset"]); ok && v > 0 {
			b.WriteString(val("explosion", strconv.Itoa(int(min(v, 400)))))
		}
	}

	// Data points.
	var labels strings.Builder
	index := 0
	for n := range s.n.Elements() {
		if !n.Is(odf.NSChart, "data-point") {
			continue
		}
		repeat, _ := strconv.Atoi(attr(n, odf.NSChart, "repeated"))
		repeat = max(1, min(repeat, maxRow))
		styled := attr(n, odf.NSChart, "style-name") != ""
		text := paragraphText(n.Child(odf.NSChart, "data-label"))
		text = strings.ToValidUTF8(text[:min(len(text), maxLabelText)], "")
		if styled || text != "" {
			l := r.d.look(n)
			for i := index; i < index+repeat && i < len(s.values.cells) && r.written < 4096; i++ {
				r.written++
				point := ""
				pointFill, pointLine := r.fill(l.graphic), r.line(l.graphic)
				if line {
					if m := r.marker(l, pointFill); m != "" {
						point += m
					}
					pointFill = ""
				}
				if v, ok := percentage(l.chart["pie-offset"]); ok && (class == "circle" || class == "ring") {
					point += val("explosion", strconv.Itoa(int(max(0, min(v, 400)))))
				}
				point += shape(pointFill, pointLine)
				if point != "" {
					invert := ""
					if class == "bar" || class == "bubble" {
						invert = flag("invertIfNegative", false)
					}
					b.WriteString(tag("c:dPt", val("idx", strconv.Itoa(i)), invert, point))
				}
				_, own := l.chart["data-label-number"]
				if _, t := l.chart["data-label-text"]; own || t || text != "" {
					if body := r.labelBody(l, class, stacked, text); body != "" {
						labels.WriteString(tag("c:dLbl", val("idx", strconv.Itoa(i)), body))
					}
				}
			}
		}
		index += repeat
	}
	merged := s.l
	for k, v := range plot.chart {
		if strings.HasPrefix(k, "data-label") || k == "label-position" {
			if _, ok := merged.chart[k]; !ok {
				merged.chart[k] = v
			}
		}
	}
	all := r.labelBody(merged, class, stacked, "")
	if all == flag("delete", true) && labels.Len() == 0 {
		all = ""
	}
	if all != "" || labels.Len() > 0 {
		if all == "" {
			all = flag("showLegendKey", false) + flag("showVal", false) + flag("showCatName", false) +
				flag("showSerName", false) + flag("showPercent", false) + flag("showBubbleSize", false)
		}
		b.WriteString(tag("c:dLbls", labels.String(), all))
	}
	switch class {
	case "bar", "line", "stock", "area":
		b.WriteString(r.trendlines(s) + r.errorBars(s, 1, false))
	case "scatter", "bubble":
		b.WriteString(r.trendlines(s) + r.errorBars(s, 2, true))
	default:
		if !s.n.Child(odf.NSChart, "regression-curve").IsZero() || !s.n.Child(odf.NSChart, "error-indicator").IsZero() {
			r.lose("trendlines", "trend lines and error bars the chart type does not take are left out")
		}
	}
	switch class {
	case "scatter", "bubble":
		b.WriteString(categoryData("xVal", r.within(s.x)) + numberData("yVal", r.within(s.values)))
	default:
		b.WriteString(categoryData("cat", r.within(cats)) + numberData("val", r.within(s.values)))
	}
	switch class {
	case "line", "scatter":
		interpolation := setting("interpolation")
		if interpolation != "" && interpolation != "none" && interpolation != "cubic-spline" {
			r.lose("interpolation", "a line that is neither straight nor a cubic spline is drawn as a spline")
		}
		b.WriteString(flag("smooth", interpolation != "" && interpolation != "none"))
	case "bubble":
		b.WriteString(numberData("bubbleSize", r.within(s.sizes)) + flag("bubble3D", false))
	}
	return tag("c:ser", b.String())
}

// group writes the chart element of a group and reports how many axes it has.
func (r *reader) group(g *group, plot look, stock map[string]markup.Node, cats data, horizontal bool) (string, int) {
	class := g.class
	list := g.series
	if class == "stock" {
		// Open, low, high, close (19.15) become open, high, low, close.
		switch len(list) {
		case 3:
			list = []*readSeries{list[1], list[0], list[2]}
		case 4:
			list = []*readSeries{list[0], list[2], list[1], list[3]}
		default:
			r.lose("stock-series", "a stock chart without three or four series becomes a line chart")
			class = "line"
		}
		if class == "stock" {
			for i, s := range list {
				c := *s
				c.index = g.series[0].index + i
				list[i] = &c
			}
		}
	}
	var sers strings.Builder
	for _, s := range list {
		c := *s
		c.class = class
		sers.WriteString(r.series(&c, plot, cats))
	}
	ids := val("axId", "1") + val("axId", "2")
	if g.secondary {
		ids = val("axId", "3") + val("axId", "4")
	}
	threeD := plot.chart["three-dimensional"] == "true"
	grouping := "standard"
	switch {
	case plot.chart["percentage"] == "true":
		grouping = "percentStacked"
	case plot.chart["stacked"] == "true":
		grouping = "stacked"
	}
	vary := flag("varyColors", false)
	angle := func() string {
		v, ok := percentage(strings.TrimSuffix(plot.chart["angle-offset"], "deg"))
		if !ok {
			v = 90
		}
		// The angle counts counterclockwise from three o'clock (20.2).
		return val("firstSliceAng", strconv.Itoa((int(math.Mod(90-v, 360))+360)%360))
	}
	var name string
	var inner string
	axes := 2
	flat := func() {
		if threeD {
			r.lose("chart-3d", "a three-dimensional chart of this type is drawn flat")
		}
	}
	switch class {
	case "bar":
		direction := "col"
		if horizontal {
			direction = "bar"
		}
		// Unstacked columns of a deep plot stand one behind another, which is
		// the standard grouping of three-dimensional columns.
		deep := threeD && !horizontal && grouping == "standard" && plot.chart["deep"] == "true"
		if grouping == "standard" && !deep {
			grouping = "clustered"
		}
		// A spacing is stated once, on an axis or the plot area.
		setting := func(name string, def int) int {
			v, ok := plot.chart[name]
			if !ok {
				v = r.axisSetting(name)
			}
			n, err := strconv.Atoi(strings.Fields(v + " x")[0])
			if err != nil {
				return def
			}
			return n
		}
		gap := val("gapWidth", strconv.Itoa(max(0, min(setting("gap-width", 100), 500))))
		overlap := setting("overlap", 0)
		if grouping != "clustered" {
			overlap = 100
		}
		inner = val("barDir", direction) + val("grouping", grouping) + vary + sers.String()
		if threeD {
			name, inner = "bar3DChart", inner+gap
			if solid := map[string]string{"cylinder": "cylinder", "cone": "cone", "pyramid": "pyramid"}[plot.chart["solid-type"]]; solid != "" {
				inner += val("shape", solid)
			}
		} else {
			lines := ""
			if plot.chart["connect-bars"] == "true" && grouping != "clustered" {
				lines = "<c:serLines/>"
			}
			name, inner = "barChart", inner+gap+val("overlap", strconv.Itoa(max(-100, min(overlap, 100))))+lines
		}
		inner += ids
		if deep {
			inner, axes = inner+val("axId", "5"), 3
		}
	case "line":
		inner = val("grouping", grouping) + vary + sers.String()
		if threeD {
			name, inner, axes = "line3DChart", inner+ids+val("axId", "5"), 3
		} else {
			name, inner = "lineChart", inner+flag("marker", true)+ids
		}
	case "area":
		name, inner = "areaChart", val("grouping", grouping)+vary+sers.String()+ids
		if threeD {
			name = "area3DChart"
		}
	case "circle", "ring":
		axes = 0
		inner = flag("varyColors", true) + sers.String()
		switch {
		case class == "ring":
			flat()
			hole := 50.0
			if v, ok := percentage(plot.chart["hole-size"]); ok {
				hole = v
			}
			name, inner = "doughnutChart", inner+angle()+val("holeSize", strconv.Itoa(int(max(10, min(hole, 90)))))
		case threeD:
			name = "pie3DChart"
		default:
			name, inner = "pieChart", inner+angle()
		}
	case "scatter":
		flat()
		name, inner = "scatterChart", val("scatterStyle", "lineMarker")+vary+sers.String()+ids
	case "bubble":
		flat()
		name, inner = "bubbleChart", vary+sers.String()+val("bubbleScale", "100")+flag("showNegBubbles", false)+ids
	case "radar", "filled-radar":
		flat()
		style := "marker"
		if class == "filled-radar" {
			style = "filled"
		}
		name, inner = "radarChart", val("radarStyle", style)+vary+sers.String()+ids
	case "stock":
		flat()
		name = "stockChart"
		inner = sers.String()
		if n, ok := stock["stock-range-line"]; ok {
			l := r.d.look(n)
			if l.graphic["stroke"] != "none" {
				inner += tag("c:hiLowLines", shape("", r.line(l.graphic)))
			}
		}
		if plot.chart["japanese-candle-stick"] == "true" {
			bar := func(local, marker string) string {
				s := ""
				if n, ok := stock[marker]; ok {
					s = r.shapeOf(r.d.look(n))
				}
				return tag("c:"+local, s)
			}
			inner += tag("c:upDownBars", val("gapWidth", "150"), bar("upBars", "stock-gain-marker"), bar("downBars", "stock-loss-marker"))
		}
		inner += ids
	case "surface":
		name = "surfaceChart"
		if threeD {
			name = "surface3DChart"
		}
		inner, axes = flag("wireframe", false)+sers.String()+ids+val("axId", "5"), 3
	}
	return tag("c:"+name, inner), axes
}

// axisSetting is the value of a property that any axis states.
func (r *reader) axisSetting(name string) string {
	area := r.d.chart.Child(odf.NSChart, "plot-area")
	for n := range area.Elements() {
		if n.Is(odf.NSChart, "axis") {
			if v, ok := r.d.look(n).chart[name]; ok {
				return v
			}
		}
	}
	return ""
}

// axis writes a category or value axis. vertical is the y dimension.
func (r *reader) axis(a *readAxis, id, cross int, value, horizontal, vertical bool) string {
	if a == nil {
		a = &readAxis{}
	}
	l := a.l
	p := l.chart
	position := "b"
	if vertical != horizontal {
		position = "l"
	}
	if strings.HasPrefix(a.name, "secondary") || id > 2 {
		position = map[string]string{"b": "t", "l": "r"}[position]
	}
	number := func(name string) (float64, bool) { return percentage(p[name]) }
	scaling := ""
	if p["logarithmic"] == "true" && value {
		scaling += val("logBase", "10")
	}
	orientation := "minMax"
	if p["reverse-direction"] == "true" {
		orientation = "maxMin"
	}
	scaling += val("orientation", orientation)
	if value {
		if v, ok := number("maximum"); ok {
			scaling += val("max", num(v))
		}
		if v, ok := number("minimum"); ok {
			scaling += val("min", num(v))
		}
	}
	deleted := a.n.IsZero() || p["visible"] == "false"
	var b strings.Builder
	b.WriteString(val("axId", strconv.Itoa(id)) + tag("c:scaling", scaling) + flag("delete", deleted) + val("axPos", position))
	var major, minor, title string
	if !a.n.IsZero() {
		for n := range a.n.Elements() {
			switch {
			case n.Is(odf.NSChart, "grid"):
				lines := shape("", r.line(r.d.look(n).graphic))
				if attr(n, odf.NSChart, "class") == "minor" {
					minor = tag("c:minorGridlines", lines)
				} else {
					major = tag("c:majorGridlines", lines)
				}
			case n.Is(odf.NSChart, "title"):
				title = r.title(n, "")
			}
		}
	}
	b.WriteString(major + minor + title)
	if l.number != "" {
		if code := r.d.numbers.Code(l.number); code != "" {
			linked := "0"
			if p["link-data-style-to-source"] == "true" {
				linked = "1"
			}
			b.WriteString(`<c:numFmt formatCode="` + escape(code) + `" sourceLinked="` + linked + `"/>`)
		}
	}
	mark := func(kind, def string) string {
		inner, hasInner := p["tick-marks-"+kind+"-inner"]
		outer, hasOuter := p["tick-marks-"+kind+"-outer"]
		switch {
		case !hasInner && !hasOuter:
			return def
		case inner == "true" && outer == "true":
			return "cross"
		case inner == "true":
			return "in"
		case outer == "true":
			return "out"
		}
		return "none"
	}
	labels := "nextTo"
	switch {
	case p["display-label"] == "false":
		labels = "none"
	case p["axis-label-position"] == "outside-start":
		labels = "low"
	case p["axis-label-position"] == "outside-end":
		labels = "high"
	}
	b.WriteString(val("majorTickMark", mark("major", "out")) + val("minorTickMark", mark("minor", "none")) + val("tickLblPos", labels))
	if !a.n.IsZero() {
		b.WriteString(shape("", r.line(l.graphic)) + textShape(l))
	}
	b.WriteString(val("crossAx", strconv.Itoa(cross)))
	// Where this axis crosses the other (20.6). Along categories the first
	// one is the usual place.
	crossesCategories := vertical && !r.values
	switch at := p["axis-position"]; at {
	case "end":
		b.WriteString(val("crosses", "max"))
	case "start":
		if crossesCategories && value {
			b.WriteString(val("crosses", "autoZero"))
		} else {
			b.WriteString(val("crosses", "min"))
		}
	default:
		if v, ok := percentage(at); ok && v != 0 {
			b.WriteString(val("crossesAt", num(v)))
		} else {
			b.WriteString(val("crosses", "autoZero"))
		}
	}
	if !value {
		b.WriteString(flag("auto", true) + val("lblAlgn", "ctr") + val("lblOffset", "100") + flag("noMultiLvlLbl", false))
		return tag("c:catAx", b.String())
	}
	b.WriteString(val("crossBetween", "between"))
	if v, ok := number("interval-major"); ok && v > 0 {
		b.WriteString(val("majorUnit", num(v)))
		if n, ok := number("interval-minor-divisor"); ok && n >= 1 {
			b.WriteString(val("minorUnit", num(v/n)))
		}
	}
	return tag("c:valAx", b.String())
}

func (r *reader) depthAxis(a *readAxis) string {
	deleted := a == nil || a.l.chart["visible"] == "false"
	return tag("c:serAx", val("axId", "5"), tag("c:scaling", val("orientation", "minMax")), flag("delete", deleted),
		val("axPos", "b"), val("majorTickMark", "out"), val("minorTickMark", "none"), val("tickLblPos", "nextTo"), val("crossAx", "2"))
}
