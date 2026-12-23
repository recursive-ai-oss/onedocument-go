package odfchart

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
)

// ---- formatting ----

func length(s string) (float64, bool) { return odf.ParseLength(s) }

func colour(v string) string {
	v = strings.TrimPrefix(v, "#")
	if len(v) != 6 {
		return ""
	}
	if _, err := strconv.ParseUint(v, 16, 32); err != nil {
		return ""
	}
	return strings.ToUpper(v)
}

func percentage(v string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
	return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
}

func solidFill(c, opacity string) string {
	alpha := ""
	if v, ok := percentage(opacity); ok && v >= 0 && v < 100 {
		alpha = `<a:alpha val="` + strconv.Itoa(int(v*1000)) + `"/>`
	}
	return tag("a:solidFill", tag(`a:srgbClr val="`+c+`"`, alpha))
}

func (r *reader) fill(g map[string]string) string {
	switch g["fill"] {
	case "none":
		return "<a:noFill/>"
	case "", "solid":
	default:
		r.lose("chart-fills", "a gradient, hatching or picture filling a chart is painted as one colour")
	}
	if c := colour(g["fill-color"]); c != "" {
		return solidFill(c, g["opacity"])
	}
	return ""
}

func (r *reader) line(g map[string]string) string {
	stroke := g["stroke"]
	if stroke == "none" {
		return tag("a:ln", "<a:noFill/>")
	}
	c, width := colour(g["stroke-color"]), ""
	if v, ok := length(g["stroke-width"]); ok && v > 0 {
		width = ` w="` + strconv.Itoa(int(min(v, 1584)*12700)) + `"`
	}
	inner := ""
	if c != "" {
		inner = solidFill(c, g["stroke-opacity"])
	}
	if stroke == "dash" {
		inner += `<a:prstDash val="` + r.preset(g["stroke-dash"]) + `"/>`
	}
	if inner == "" && width == "" {
		return ""
	}
	return tag("a:ln"+width, inner)
}

// preset is the preset dash closest to a draw:stroke-dash.
func (r *reader) preset(name string) string {
	for preset := range presetDashes {
		if name == preset {
			return preset
		}
	}
	d := r.d.dashes[name]
	short := func(local string) bool {
		s := attr(d, odf.NSDraw, local)
		if v, ok := percentage(s); ok && strings.HasSuffix(s, "%") {
			return v <= 150
		}
		v, ok := length(s)
		return ok && v <= 1.5
	}
	mixed := attr(d, odf.NSDraw, "dots2") != ""
	switch {
	case mixed:
		return "dashDot"
	case short("dots1-length"):
		return "sysDot"
	}
	return "dash"
}

func shape(fill, line string) string {
	if fill == "" && line == "" {
		return ""
	}
	return tag("c:spPr", fill, line)
}

func (r *reader) shapeOf(l look) string { return shape(r.fill(l.graphic), r.line(l.graphic)) }

func runProperties(name string, t map[string]string) string {
	var attrs, inner string
	if v, ok := length(t["font-size"]); ok && v >= 1 && v <= 4000 {
		attrs += ` sz="` + strconv.Itoa(int(math.Round(v*100))) + `"`
	}
	if t["font-weight"] == "bold" {
		attrs += ` b="1"`
	}
	if t["font-style"] == "italic" {
		attrs += ` i="1"`
	}
	if c := colour(t["color"]); c != "" {
		inner += solidFill(c, "")
	}
	if f := strings.Trim(t["font-family"], `'"`); f != "" {
		inner += `<a:latin typeface="` + escape(f) + `"/>`
	}
	if attrs == "" && inner == "" {
		return ""
	}
	return tag(name+attrs, inner)
}

// body is the a:bodyPr of the counterclockwise degrees of
// style:rotation-angle.
func body(l look) string {
	v, ok := percentage(strings.TrimSuffix(l.chart["rotation-angle"], "deg"))
	if !ok || v == 0 {
		return "<a:bodyPr/>"
	}
	v = math.Mod(360-math.Mod(v, 360), 360)
	if v > 180 {
		v -= 360
	}
	if v < -90 || v > 90 {
		return "<a:bodyPr/>"
	}
	return `<a:bodyPr rot="` + strconv.Itoa(int(v*60000)) + `"/>`
}

func textShape(l look) string {
	p := runProperties("a:defRPr", l.text)
	b := body(l)
	if p == "" && b == "<a:bodyPr/>" {
		return ""
	}
	if p == "" {
		p = "<a:defRPr/>"
	}
	return tag("c:txPr", b, "<a:lstStyle/>", tag("a:p", tag("a:pPr", p), `<a:endParaRPr lang="en-US"/>`))
}

// ---- parts of the chart ----

type readSeries struct {
	n     markup.Node
	l     look
	class string
	index int
	// What the series reads.
	name, x, values, sizes data
	secondary              bool
}

type readAxis struct {
	n    markup.Node
	l    look
	name string
}

type group struct {
	class     string
	secondary bool
	series    []*readSeries
}

// manual is the c:layout of a part placed by hand, in fractions of the chart.
func (r *reader) manual(n markup.Node, inner bool, sized bool) string {
	width, okW := length(attr(r.d.chart, odf.NSSVG, "width"))
	height, okH := length(attr(r.d.chart, odf.NSSVG, "height"))
	x, okX := length(attr(n, odf.NSSVG, "x"))
	y, okY := length(attr(n, odf.NSSVG, "y"))
	if !okW || !okH || !okX || !okY || width <= 0 || height <= 0 {
		return ""
	}
	fraction := func(v float64) string { return num(math.Round(max(0, min(v, 1))*10000) / 10000) }
	out := ""
	if sized {
		target := "outer"
		if inner {
			target = "inner"
		}
		out = val("layoutTarget", target)
	}
	out += val("xMode", "edge") + val("yMode", "edge") + val("x", fraction(x/width)) + val("y", fraction(y/height))
	if sized {
		w, ok1 := length(attr(n, odf.NSSVG, "width"))
		h, ok2 := length(attr(n, odf.NSSVG, "height"))
		if !ok1 || !ok2 || w <= 0 || h <= 0 {
			return ""
		}
		out += val("w", fraction(w/width)) + val("h", fraction(h/height))
	}
	return tag("c:layout", tag("c:manualLayout", out))
}

func (r *reader) title(n markup.Node, extra string) string {
	l := r.d.look(n)
	p := runProperties("a:defRPr", l.text)
	if p == "" {
		p = "<a:defRPr/>"
	}
	layout := ""
	if l.chart["auto-position"] == "false" {
		layout = r.manual(n, false, false)
	}
	tx := ""
	if address := attr(n, odf.NSTable, "cell-range"); address != "" {
		if d := r.resolve(address, 1, 1); d.ref != "" {
			tx = tag("c:tx", textReference(d))
		}
	}
	if tx == "" {
		text := paragraphText(n)
		if extra != "" {
			text += "\n" + extra
		}
		var paragraphs strings.Builder
		for line := range strings.SplitSeq(text, "\n") {
			paragraphs.WriteString(tag("a:p", tag("a:pPr", p), tag("a:r", `<a:rPr lang="en-US"/>`, tag("a:t", escape(line)))))
		}
		tx = tag("c:tx", tag("c:rich", body(l), "<a:lstStyle/>", paragraphs.String()))
		return tag("c:title", tx, layout, flag("overlay", false), r.shapeOf(l))
	}
	return tag("c:title", tx, layout, flag("overlay", false), r.shapeOf(l), textShape(l))
}

var chartClasses = map[string]bool{"bar": true, "line": true, "area": true, "circle": true, "ring": true, "scatter": true,
	"bubble": true, "radar": true, "filled-radar": true, "stock": true, "surface": true}

// className is the local name of a chart:class value.
func className(v string) string {
	if _, local, ok := strings.Cut(v, ":"); ok {
		return local
	}
	return v
}

func (r *reader) chartSpace() (string, bool) {
	c := r.d.chart
	chartClass := className(attr(c, odf.NSChart, "class"))
	plotArea := c.Child(odf.NSChart, "plot-area")
	plot := r.d.look(plotArea)

	axes := map[string]*readAxis{}
	var series []*readSeries
	var categories string
	var region markup.Node
	stock := map[string]markup.Node{}
	var wall markup.Node
	for n := range plotArea.Elements() {
		if n.NamespaceURI() != odf.NSChart {
			continue
		}
		switch n.LocalName() {
		case "coordinate-region":
			region = n
		case "wall":
			wall = n
		case "stock-gain-marker", "stock-loss-marker", "stock-range-line":
			stock[n.LocalName()] = n
		case "axis":
			name := attr(n, odf.NSChart, "name")
			dimension := attr(n, odf.NSChart, "dimension")
			if name != "primary-x" && name != "primary-y" && name != "secondary-x" && name != "secondary-y" && name != "primary-z" {
				name = "primary-" + dimension
				if axes[name] != nil {
					name = "secondary-" + dimension
				}
			}
			a := &readAxis{n: n, l: r.d.look(n), name: name}
			axes[name] = a
			if address := attr(n.Child(odf.NSChart, "categories"), odf.NSTable, "cell-range-address"); address != "" && categories == "" {
				categories = address
			}
		case "series":
			if len(series) >= maxReadSeries {
				r.lose("chart-size", "a chart with very many series keeps the first")
				continue
			}
			s := &readSeries{n: n, l: r.d.look(n), class: className(attr(n, odf.NSChart, "class")), index: len(series)}
			switch {
			case s.class == "":
				s.class = chartClass
			case chartClass == "ring" && s.class == "circle", chartClass == "filled-radar" && s.class == "radar":
				s.class = chartClass
			}
			if !chartClasses[s.class] {
				r.lose("chart-types", "a chart type the Office formats do not have is left out")
				continue
			}
			s.secondary = strings.HasPrefix(attr(n, odf.NSChart, "attached-axis"), "secondary")
			series = append(series, s)
		}
	}
	for n := range c.Elements() {
		if n.NamespaceURI() == odf.NSDraw {
			r.lose("chart-shapes", "shapes drawn on a chart are left out")
		}
	}
	if len(series) == 0 {
		r.lose("empty-charts", "a chart without series is left out")
		return "", false
	}

	surface := r.surface(series, categories)
	var cats data
	if surface != nil {
		series, cats = surface.series, surface.categories
	} else {
		r.seriesData(series, categories != "")
		if categories != "" {
			cats = r.resolve(categories, 1, 2)
		}
	}

	// One chart element for each class and pair of axes, in the order of the
	// series.
	var groups []*group
	for _, s := range series {
		var g *group
		for _, x := range groups {
			if x.class == s.class && x.secondary == s.secondary {
				g = x
			}
		}
		if g == nil {
			g = &group{class: s.class, secondary: s.secondary}
			groups = append(groups, g)
		}
		g.series = append(g.series, s)
	}
	if len(groups) > 16 {
		groups = groups[:16]
	}

	horizontal := plot.chart["vertical"] == "true"
	var out strings.Builder
	layout := ""
	if plot.chart["auto-position"] != "true" && plot.chart["auto-size"] != "true" {
		if !region.IsZero() {
			layout = r.manual(region, true, true)
		}
		if layout == "" {
			layout = r.manual(plotArea, false, true)
		}
	}
	out.WriteString(layout)
	cartesian, cartesianSecondary := false, false
	var depth bool
	for _, g := range groups {
		xml, axisIDs := r.group(g, plot, stock, cats, horizontal)
		out.WriteString(xml)
		if axisIDs > 0 {
			if g.secondary {
				cartesianSecondary = true
			} else {
				cartesian = true
			}
			depth = depth || axisIDs == 3
		}
	}
	values := groups[0].class == "scatter" || groups[0].class == "bubble"
	r.values = values
	if cartesian {
		out.WriteString(r.axis(axes["primary-x"], 1, 2, values, horizontal, false))
		out.WriteString(r.axis(axes["primary-y"], 2, 1, true, horizontal, true))
	}
	if cartesianSecondary {
		x := axes["secondary-x"]
		if x == nil {
			x = &readAxis{name: "secondary-x"}
		}
		out.WriteString(r.axis(x, 3, 4, values, horizontal, false))
		out.WriteString(r.axis(axes["secondary-y"], 4, 3, true, horizontal, true))
	}
	if depth {
		out.WriteString(r.depthAxis(axes["primary-z"]))
	}
	if !wall.IsZero() {
		out.WriteString(r.shapeOf(r.d.look(wall)))
	}

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
		`<c:chartSpace xmlns:c="` + nsC + `" xmlns:a="` + nsA + `" xmlns:r="` + nsR + `">` + val("roundedCorners", "0") + "<c:chart>")
	title := c.Child(odf.NSChart, "title")
	subtitle := paragraphText(c.Child(odf.NSChart, "subtitle"))
	if subtitle != "" {
		r.lose("chart-subtitles", "the subtitle of a chart becomes a line of its title")
		if title.IsZero() {
			title, subtitle = c.Child(odf.NSChart, "subtitle"), ""
		}
	}
	if !c.Child(odf.NSChart, "footer").IsZero() {
		r.lose("chart-footers", "the footer of a chart is left out")
	}
	if !title.IsZero() {
		b.WriteString(r.title(title, subtitle))
		b.WriteString(flag("autoTitleDeleted", false))
	} else {
		b.WriteString(flag("autoTitleDeleted", true))
	}
	if plot.chart["three-dimensional"] == "true" {
		b.WriteString(tag("c:view3D", val("rotX", "15"), val("rotY", "20"), flag("rAngAx", plot.chart["right-angled-axes"] != "false")))
	}
	b.WriteString(tag("c:plotArea", out.String()))
	if legend := c.Child(odf.NSChart, "legend"); !legend.IsZero() {
		l := r.d.look(legend)
		position := map[string]string{"start": "l", "end": "r", "top": "t", "bottom": "b", "top-start": "t", "top-end": "tr",
			"bottom-start": "b", "bottom-end": "r"}[attr(legend, odf.NSChart, "legend-position")]
		at := ""
		if position == "" || l.chart["auto-position"] == "false" {
			at = r.manual(legend, false, false)
		}
		if position == "" {
			position = "r"
		}
		b.WriteString(tag("c:legend", val("legendPos", position), at, flag("overlay", false), r.shapeOf(l), textShape(l)))
	}
	b.WriteString(flag("plotVisOnly", plot.chart["include-hidden-cells"] == "false"))
	blanks := "gap"
	switch plot.chart["treat-empty-cells"] {
	case "use-zero":
		blanks = "zero"
	case "ignore":
		blanks = "span"
	}
	b.WriteString(val("dispBlanksAs", blanks) + "</c:chart>")
	area := r.d.look(c)
	b.WriteString(r.shapeOf(area) + textShape(area) + "</c:chartSpace>")
	return b.String(), true
}

// seriesData reads the ranges of every series. Without a description of them
// the table holds the categories in its first column and then, for each
// series, what it reads in the columns that follow.
func (r *reader) seriesData(series []*readSeries, categories bool) {
	seen := map[string]data{}
	var x data
	column := func(address string) data {
		if d, ok := seen[address]; ok {
			return d
		}
		r.next++
		d := r.resolve(address, r.next, 2)
		seen[address] = d
		return d
	}
	for _, s := range series {
		var domains []string
		for n := range s.n.Elements() {
			if n.Is(odf.NSChart, "domain") {
				domains = append(domains, attr(n, odf.NSTable, "cell-range-address"))
			}
		}
		values := attr(s.n, odf.NSChart, "values-cell-range-address")
		switch s.class {
		case "scatter":
			if len(domains) > 0 && domains[0] != "" {
				x = column(domains[0])
			}
			s.x = x
			s.values = column(values)
		case "bubble":
			// The first domain is y, the second x, and the values are the
			// sizes (19.597.3).
			if len(domains) > 1 {
				x = column(domains[1])
			}
			s.x = x
			if len(domains) > 0 {
				s.values = column(domains[0])
				s.sizes = column(values)
			} else {
				s.values = column(values)
			}
		default:
			s.values = column(values)
		}
		if address := attr(s.n, odf.NSChart, "label-cell-address"); address != "" {
			s.name = r.resolve(address, r.next, 1)
		}
	}
}

type surfaceData struct {
	series     []*readSeries
	categories data
}

// surface splits the one series of a surface over a range into a series for
// each of its rows (19.15.1).
func (r *reader) surface(series []*readSeries, categories string) *surfaceData {
	s := series[0]
	if s.class != "surface" || len(series) > 1 {
		return nil
	}
	a, ok := parseAddress(attr(s.n, odf.NSChart, "values-cell-range-address"))
	if !ok || a.table != "local-table" || a.lastRow == a.row || a.lastCol == a.col {
		return nil
	}
	var domains []string
	for n := range s.n.Elements() {
		if n.Is(odf.NSChart, "domain") {
			domains = append(domains, attr(n, odf.NSTable, "cell-range-address"))
		}
	}
	out := &surfaceData{}
	if len(domains) == 2 {
		out.categories = r.resolve(domains[1], 1, 1)
	} else if categories != "" {
		out.categories = r.resolve(categories, 1, 2)
	}
	for row := a.row; row <= min(a.lastRow, len(r.table)) && len(out.series) < maxReadSeries; row++ {
		one := *s
		one.index = len(out.series)
		values := area{col: a.col, row: row, lastCol: a.lastCol, lastRow: row}
		one.values = data{ref: values.formula("Sheet1"), cells: r.block(values)}
		if len(domains) > 0 {
			if names, ok := parseAddress(domains[0]); ok {
				at := area{col: names.col, row: names.row + row - a.row, lastCol: names.col, lastRow: names.row + row - a.row}
				one.name = data{ref: at.formula("Sheet1"), cells: r.block(at)}
			}
		}
		out.series = append(out.series, &one)
	}
	if len(out.series) == 0 {
		return nil
	}
	return out
}
