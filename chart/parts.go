package chart

import (
	"math"
	"strconv"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

// nsCS is the namespace of the chart style and colour parts.
const nsCS = "http://schemas.microsoft.com/office/drawing/2012/chartStyle"

const (
	maxStyleColors     = 256
	maxStyleVariations = 64
)

// styleParts is what the chart style and colour parts of a chart say.
type styleParts struct {
	entries *[elements]*styleEntry // nil without a style part
	marker  *Marker
	// The colour part: the colours, the transforms of each round through them
	// and the method that maps an index to one.
	colors     []drawing.Color
	variations [][]drawing.ColorTransform
	method     string
}

// styleRef is an lnRef, fillRef or fontRef of a style entry.
type styleRef struct {
	idx  int
	font string // "major" or "minor" of a fontRef
	// The colour is written, or comes from the colour part: from the index-th
	// item's when auto, else from the fixed one.
	color    drawing.Color
	fromList bool
	auto     bool
	fixed    int
	ops      []drawing.ColorTransform
}

type styleEntry struct {
	line, fill, font styleRef
	widthScale       float64
	spPr             *Format
	text             TextFormat
}

var entryElements = map[string]element{
	"chartArea": elChartArea, "plotArea": elPlotArea, "categoryAxis": elCategoryAxis, "valueAxis": elValueAxis,
	"seriesAxis": elSeriesAxis, "gridlineMajor": elMajorGrid, "gridlineMinor": elMinorGrid, "title": elTitle,
	"axisTitle": elAxisTitle, "legend": elLegend, "dataLabel": elDataLabel, "dataTable": elDataTable,
	"dataPoint": elDataPoint, "dataPointLine": elDataPointLine, "dataPointMarker": elDataPointMarker,
	"upBar": elUpBar, "downBar": elDownBar, "dropLine": elDropLine, "hiLoLine": elHighLowLine,
	"errorBar": elErrorBar, "seriesLine": elSeriesLine, "trendline": elTrendline, "trendlineLabel": elTrendlineLabel,
}

var colorOps = func() map[string]drawing.ColorOp {
	m := map[string]drawing.ColorOp{}
	for op := drawing.OpTint; op <= drawing.OpInvGamma; op++ {
		m[op.String()] = op
	}
	return m
}()

// SetStyleParts gives the chart the content of its chart style part and of its
// chart colour style part ([MS-ODRAWXML] 2.8), either of which may be nil for
// none. They decide what the parts of the chart look like where the chart
// gives no formatting, ahead of [Chart.Style]. [Find] does this itself. A part
// that cannot be read is an error and leaves the chart as it was.
func (c *Chart) SetStyleParts(style, colors []byte, opts ...Option) error {
	var cfg config
	for _, o := range opts {
		o.apply(&cfg)
	}
	root := func(data []byte, name string) (markup.Node, error) {
		doc, err := markup.Parse(data, markup.WithLimits(cfg.lim))
		if err != nil {
			return markup.Node{}, err
		}
		if r := doc.Root(); r.Is(nsCS, name) {
			return r, nil
		}
		return markup.Node{}, diag.NewError(diag.ErrFormat, "chart.style", diag.Location{}, "the root element is not cs:"+name)
	}
	var out styleParts
	if style != nil {
		r, err := root(style, "chartStyle")
		if err != nil {
			return err
		}
		out.readStyle(r)
	}
	if colors != nil {
		r, err := root(colors, "colorStyle")
		if err != nil {
			return err
		}
		out.readColors(r)
	}
	c.parts = out
	return nil
}

func (p *styleParts) readColors(root markup.Node) {
	p.method = attr(root, "meth")
	for e := range root.Elements() {
		if e.Is(nsCS, "variation") {
			if len(p.variations) < maxStyleVariations {
				p.variations = append(p.variations, transforms(e))
			}
			continue
		}
		if c := drawing.ParseColor(e); c.IsSet() && len(p.colors) < maxStyleColors {
			p.colors = append(p.colors, c)
		}
	}
}

// transforms reads the colour transforms among the children of n.
func transforms(n markup.Node) []drawing.ColorTransform {
	var out []drawing.ColorTransform
	for e := range n.Elements() {
		op, ok := colorOps[e.LocalName()]
		if !ok || len(out) >= 32 {
			continue
		}
		v, _ := strconv.ParseInt(attr(e, "val"), 10, 32)
		out = append(out, drawing.ColorTransform{Op: op, Val: int32(v)})
	}
	return out
}

func readRef(n markup.Node) styleRef {
	r := styleRef{}
	if n.IsZero() {
		return r
	}
	switch v := attr(n, "idx"); v {
	case "major", "minor":
		r.font = v
	default:
		i, _ := strconv.Atoi(v)
		r.idx = max(0, min(i, 2000))
	}
	for e := range n.Elements() {
		if e.Is(nsCS, "styleClr") {
			r.fromList, r.ops = true, transforms(e)
			v := attr(e, "val")
			r.auto = v == "auto"
			i, err := strconv.ParseUint(v, 10, 16)
			if err == nil {
				r.fixed = int(i)
			}
		} else if c := drawing.ParseColor(e); c.IsSet() {
			r.color = c
		}
	}
	return r
}

func (p *styleParts) readStyle(root markup.Node) {
	p.entries = &[elements]*styleEntry{}
	for e := range root.Elements() {
		if e.Is(nsCS, "dataPointMarkerLayout") {
			size, err := strconv.Atoi(attr(e, "size"))
			if err != nil {
				size = 5
			}
			p.marker = &Marker{Symbol: attr(e, "symbol"), Size: max(2, min(72, size))}
			continue
		}
		el, ok := entryElements[e.LocalName()]
		if !ok || e.Name().Space != nsCS {
			continue
		}
		s := &styleEntry{widthScale: 1}
		for c := range e.Elements() {
			switch {
			case c.Is(nsCS, "lnRef"):
				s.line = readRef(c)
			case c.Is(nsCS, "fillRef"):
				s.fill = readRef(c)
			case c.Is(nsCS, "fontRef"):
				s.font = readRef(c)
			case c.Is(nsCS, "lineWidthScale"):
				if v, ok := number(c.Text()); ok && v > 0 {
					s.widthScale = min(v, 100)
				}
			case c.Is(nsCS, "spPr"):
				s.spPr = formatOf(c)
			case c.Is(nsCS, "defRPr"):
				runProperties(&s.text, c)
			}
		}
		p.entries[el] = s
	}
}

func (p *styleParts) hasColors() bool { return len(p.colors) > 0 }

// color is the index-th of count colours of the colour part.
func (p *styleParts) color(index, count int) (drawing.Color, bool) {
	n := len(p.colors)
	if n == 0 {
		return drawing.Color{}, false
	}
	switch p.method {
	case "withinLinear", "withinLinearReversed", "acrossLinear", "acrossLinearReversed":
		// 2.8.4.2 says only that brightness runs from darker to lighter; the
		// steps are those of the built-in styles.
		c := p.colors[0]
		if p.method[0] == 'a' {
			c = p.colors[index%n]
		}
		if p.method == "withinLinearReversed" || p.method == "acrossLinearReversed" {
			index = count - 1 - index
		}
		return fade(c, index, count), true
	}
	c := p.colors[index%n]
	if len(p.variations) > 0 {
		for _, t := range p.variations[(index/n)%len(p.variations)] {
			c = c.With(t.Op, t.Val)
		}
	}
	return c, true
}

// refColor is the colour a reference stands for.
func (p *styleParts) refColor(r styleRef, index, count int) drawing.Color {
	c := r.color
	if r.fromList {
		i := r.fixed
		if r.auto {
			i = index
		}
		var ok bool
		if c, ok = p.color(i, max(count, i+1)); !ok {
			c = drawing.ThemeColorRef(accents[i%6])
		}
		for _, t := range r.ops {
			c = c.With(t.Op, t.Val)
		}
	}
	return c
}

// partStyle is what the style part says about an element.
func (l *layouter) partStyle(e element, index, count int) (paints, bool) {
	p := &l.c.parts
	if p.entries == nil || p.entries[e] == nil {
		return paints{}, false
	}
	s := p.entries[e]
	var out paints
	// phClr stands for the colour of the reference.
	fc := p.refColor(s.fill, index, count)
	var spread drawing.Fill
	if s.spPr != nil {
		spread = s.spPr.Fill
	}
	switch {
	case spread.Kind != drawing.FillUnset:
		out.fill = l.paintWith(spread, nil, fc)
	case s.fill.idx > 0:
		f := l.c.styles().Format.Fill(s.fill.idx)
		if f.Kind != drawing.NoFill && f.Kind != drawing.FillUnset {
			var auto *Paint
			if fc.IsSet() {
				auto = &Paint{Color: l.rgb(fc)}
			}
			out.fill = l.paintWith(f, auto, fc)
		}
	}
	lc := p.refColor(s.line, index, count)
	var lines []drawing.Line
	if s.line.idx > 0 {
		lines = append(lines, l.c.styles().Format.Line(s.line.idx))
	}
	if s.spPr != nil && s.spPr.HasLine {
		lines = append(lines, s.spPr.Line)
	}
	if len(lines) > 0 {
		width := 0.75
		var fill drawing.Fill
		var dash string
		for _, ln := range lines {
			if ln.Width.Set {
				width = float64(ln.Width.Value) / 12700
			}
			if ln.Fill.Kind != drawing.FillUnset {
				fill = ln.Fill
			}
			if ln.Dash.Set {
				dash = ln.Dash.Value
			}
		}
		width = max(0, min(100, float64(width*s.widthScale)))
		if paint := l.paintWith(fill, nil, lc); paint != nil && width > 0 && !math.IsNaN(width) {
			out.line = &Stroke{Color: paint.Color, Width: width}
			for _, v := range dashes[dash] {
				out.line.Dash = append(out.line.Dash, float64(v*max(width, 0.5)))
			}
		}
	}
	return out, true
}

// partText applies what the style part says about the text of an element.
func (l *layouter) partText(e element, st textStyle) (textStyle, bool) {
	p := &l.c.parts
	if p.entries == nil || p.entries[e] == nil {
		return st, false
	}
	s := p.entries[e]
	ph := p.refColor(s.font, 0, 1)
	if v, ok := l.c.Color(ph); ok {
		st.color = v
	}
	switch s.font.font {
	case "major":
		st.family = l.c.Typeface("+mj-lt")
	case "minor":
		st.family = l.c.Typeface("+mn-lt")
	}
	own := s.text
	if own.Color.IsSet() {
		if v, ok := own.Color.Resolve(drawing.ColorContext{Scheme: &l.c.styles().Colors, Map: l.c.ColorMap, Placeholder: ph}); ok {
			st.color = v
		}
		own.Color = drawing.Color{}
	}
	return l.c.with(st, &own), true
}
