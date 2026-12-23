package chart

import (
	"math"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
)

// ---- data labels ----

// seriesLabels are the labels that apply to the points of a series.
type seriesLabels struct {
	all    *Labels
	points map[int]*PointLabel
}

func newSeriesLabels(g *Group, s *Series) seriesLabels {
	l := seriesLabels{all: s.Labels}
	if l.all == nil {
		l.all = g.Labels
	}
	if l.all != nil && len(l.all.Points) > 0 {
		l.points = map[int]*PointLabel{}
		for _, p := range l.all.Points {
			l.points[p.Index] = p
		}
	}
	return l
}

func (s seriesLabels) at(i int) (*Labels, string) {
	if p := s.points[i]; p != nil {
		if p.Deleted {
			return nil, ""
		}
		return &p.Labels, p.Rich
	}
	if s.all == nil || s.all.Deleted {
		return nil, ""
	}
	return s.all, ""
}

// labelText composes the text of a data label. share is the part of the whole
// for percentages, NaN where there is none.
func (l *layouter) labelText(lb *Labels, s *Series, category string, value, share float64) []string {
	var parts []string
	if lb.SeriesName {
		parts = append(parts, seriesName(s))
	}
	if lb.Category {
		parts = append(parts, category)
	}
	code := lb.FormatCode
	if code == "" && s.Values != nil {
		code = s.Values.FormatCode
	}
	if lb.Value && !math.IsNaN(value) {
		parts = append(parts, l.format(value, code))
	}
	if lb.Percent && !math.IsNaN(share) {
		pc := "0%"
		if strings.Contains(lb.FormatCode, "%") {
			pc = lb.FormatCode
		}
		parts = append(parts, l.format(share, pc))
	}
	if len(parts) == 0 {
		return nil
	}
	sep := lb.Separator
	if sep == "" {
		sep = ", "
		if lb.Percent {
			sep = "\n"
		}
	}
	return strings.Split(strings.Join(parts, sep), "\n")
}

// label draws a data label beside the point (x, y): to the side that dx, dy
// point to, or over it when both are zero.
func (l *layouter) label(lines []string, st textStyle, lb *Labels, x, y, dx, dy float64) {
	if len(lines) == 0 {
		return
	}
	w, h := l.block(lines, st)
	x += float64(dx * (float64(w/2) + 3))
	y += float64(dy * (float64(h/2) + 2))
	l.frame(elDataLabel, lb.Format, Rect{x - float64(w/2), y - float64(h/2), w, h})
	l.lines(lines, st, x, y-float64(h/2))
}

func (p *plotter) category(i int) string {
	if i < len(p.cats) {
		return p.cats[i]
	}
	return ""
}

// pointLabels draws the data labels of the line and point series of a layer;
// bars label themselves.
func (p *plotter) pointLabels(ly *layer) {
	g := ly.g
	switch g.Type {
	case Line, Scatter, Area, Bubble:
	default:
		return
	}
	for _, ps := range ly.series {
		labels := newSeriesLabels(g, ps.s)
		if labels.all == nil {
			continue
		}
		for i := range ps.top {
			lb, rich := labels.at(ps.index(i))
			if lb == nil || math.IsNaN(ps.top[i]) {
				continue
			}
			category := p.category(i)
			if p.xa.values {
				category = p.format(ps.x[i], p.xa.source)
			}
			value := ps.value[i]
			share := math.NaN()
			lines := p.labelText(lb, ps.s, category, value, share)
			if lb.BubbleSize && ps.s.BubbleSizes != nil && i < len(ps.s.BubbleSizes.Numbers) {
				lines = append(lines, general(ps.s.BubbleSizes.Numbers[i]))
			}
			if rich != "" {
				lines = strings.Split(rich, "\n")
			}
			x, y := p.position(ly.y, ps, i, ps.top[i])
			dx, dy := 1.0, 0.0
			switch lb.Position {
			case "l":
				dx = -1
			case "t":
				dx, dy = 0, -1
			case "b":
				dx, dy = 0, 1
			case "ctr":
				dx = 0
			}
			if g.Type == Area && !math.IsNaN(ps.base[i]) {
				_, y = p.position(ly.y, ps, i, (ps.base[i]+ps.top[i])/2)
				dx, dy = 0, 0
			} else if g.Type == Area && lb.Position == "" {
				dx, dy = 0, -1
			}
			p.label(lines, p.textOf(elDataLabel, lb.Text), lb, x, y, dx, dy)
		}
	}
}

// ---- bars ----

func (p *plotter) bars() {
	for _, ly := range p.layers {
		g := ly.g
		if g.Type != Column && g.Type != Bar || len(ly.series) == 0 || p.n == 0 {
			continue
		}
		slots := len(ly.series)
		overlap := float64(g.Overlap) / 100
		if g.Grouping != Standard {
			slots, overlap = 1, 0
		}
		slot := 1 / float64(p.n)
		width := slot / (float64(slots) - float64(float64(slots-1)*overlap) + float64(g.GapWidth)/100)
		base := p.cross(ly.y)
		var labelled []func()
		for j, ps := range ly.series {
			k := j
			if g.Grouping != Standard {
				k = 0
			}
			offset := float64(width*float64(g.GapWidth)) / 200
			offset += float64(float64(k) * width * (1 - overlap))
			points := overrides(ps.s)
			labels := newSeriesLabels(g, ps.s)
			for i := range min(p.n, len(ps.top)) {
				top, from := ps.top[i], ps.base[i]
				if math.IsNaN(top) {
					continue
				}
				if math.IsNaN(from) {
					from = base
				}
				lo := float64(float64(i)*slot) + offset
				hi := lo + width
				if p.xa.a.Reverse {
					lo, hi = 1-hi, 1-lo
				}
				x0, y0 := p.at(lo, ly.y.frac(from))
				x1, y1 := p.at(hi, ly.y.frac(top))
				index := ps.index(i)
				fill, stroke := p.styleOf(g, ps.s, points[index], index)
				invert := ps.s.InvertIfNegative
				if o := points[index]; o != nil {
					invert = o.InvertIfNegative || invert
				}
				if invert && ps.value[i] < 0 && fill != nil {
					if stroke == nil {
						stroke = &Stroke{Color: fill.Color, Width: 0.75}
					}
					fill = &Paint{Color: p.c.scheme("bg1", 0, 0)}
				}
				x, y := min(x0, x1), min(y0, y1)
				w, h := math.Abs(x1-x0), math.Abs(y1-y0)
				p.rect(x, y, w, h, fill, stroke)
				lb, rich := labels.at(index)
				if lb == nil {
					continue
				}
				lines := p.labelText(lb, ps.s, p.category(i), ps.value[i], math.NaN())
				if rich != "" {
					lines = strings.Split(rich, "\n")
				}
				position := lb.Position
				if position == "" {
					position = "outEnd"
					if g.Grouping != Standard {
						position = "ctr"
					}
				}
				st := p.textOf(elDataLabel, lb.Text)
				// The direction in which the bar grows on the page.
				grow := 1.0
				if ly.y.frac(top) < ly.y.frac(from) || top < from && ly.y.frac(top) == ly.y.frac(from) {
					grow = -1
				}
				mid := p.across((lo + hi) / 2)
				end, start := p.along(ly.y.frac(top)), p.along(ly.y.frac(from))
				lw, lh := p.block(lines, st)
				depth := lh
				if p.horizontal {
					depth = lw
				}
				sign := grow
				if !p.horizontal {
					sign = -grow
				}
				var at float64
				switch position {
				case "ctr":
					at = (end + start) / 2
				case "inBase":
					at = start + float64(sign*(float64(depth/2)+2))
				case "inEnd":
					at = end - float64(sign*(float64(depth/2)+2))
				default:
					at = end + float64(sign*(float64(depth/2)+2))
				}
				labelled = append(labelled, func() {
					if p.horizontal {
						p.label(lines, st, lb, at, mid, 0, 0)
					} else {
						p.label(lines, st, lb, mid, at, 0, 0)
					}
				})
			}
		}
		for _, draw := range labelled {
			draw()
		}
	}
}

// ---- areas ----

func (p *plotter) areas(ly *layer) {
	if p.n == 0 {
		return
	}
	base := p.cross(ly.y)
	for _, ps := range ly.series {
		var path Path
		for i := range min(p.n, len(ps.top)) {
			v := ps.top[i]
			if math.IsNaN(v) {
				v = base
			}
			x, y := p.at(p.center(i), ly.y.frac(v))
			if i == 0 {
				path.move(x, y)
			} else {
				path.line(x, y)
			}
		}
		for i := min(p.n, len(ps.base)) - 1; i >= 0; i-- {
			v := ps.base[i]
			if math.IsNaN(v) {
				v = base
			}
			path.line(p.at(p.center(i), ly.y.frac(v)))
		}
		path.close()
		fill, stroke := p.seriesStyle(ly.g, ps.s)
		p.draw(path, fill, stroke)
	}
}

// ---- lines and points ----

// through draws a polyline, or a smooth curve through the points.
func through(pts []Pos, smooth bool) Path {
	var p Path
	for i, q := range pts {
		switch {
		case i == 0:
			p.move(q.X, q.Y)
		case !smooth:
			p.line(q.X, q.Y)
		default:
			// A Catmull-Rom spline written as Bézier curves.
			a, b := pts[max(i-2, 0)], pts[i-1]
			d := pts[min(i+1, len(pts)-1)]
			p.cubic(Pos{b.X + (q.X-a.X)/6, b.Y + (q.Y-a.Y)/6}, Pos{q.X - (d.X-b.X)/6, q.Y - (d.Y-b.Y)/6}, q)
		}
	}
	return p
}

// runs splits the points of a series where the line breaks.
func (p *plotter) runs(y *axisState, ps *plotSeries) [][]Pos {
	var out [][]Pos
	var run []Pos
	end := func() {
		if len(run) > 0 {
			out = append(out, run)
			run = nil
		}
	}
	for i, v := range ps.top {
		// A date without a point does not break the line.
		if p.date != nil && ps.index(i) < 0 {
			continue
		}
		if math.IsNaN(v) || p.xa.values && math.IsNaN(ps.x[i]) {
			if p.c.Blanks != BlanksSpan {
				end()
			}
			continue
		}
		x, yy := p.position(y, ps, i, v)
		run = append(run, Pos{x, yy})
	}
	end()
	return out
}

func (p *plotter) lineLayer(ly *layer) {
	g := ly.g
	if g.Type == Line {
		if g.DropLines {
			if st := p.stroke(g.LineFormat, p.el(elDropLine).line, 0.75); st != nil {
				for i := range p.n {
					lo, ok := math.Inf(-1), false
					for _, ps := range ly.series {
						if i < len(ps.top) && !math.IsNaN(ps.top[i]) {
							lo, ok = max(lo, ps.top[i]), true
						}
					}
					if ok {
						x0, y0 := p.at(p.center(i), ly.y.frac(p.cross(ly.y)))
						x1, y1 := p.at(p.center(i), ly.y.frac(lo))
						p.segment(x0, y0, x1, y1, st)
					}
				}
			}
		}
		if g.HighLowLines {
			p.highLow(ly)
		}
		if g.UpDownBars {
			p.upDown(ly)
		}
	}
	for _, ps := range ly.series {
		s := ps.s
		if st := p.lineStroke(g, s); st != nil {
			smooth := s.Smooth || g.Type == Scatter && strings.HasPrefix(string(g.Style), "smooth")
			for _, run := range p.runs(ly.y, ps) {
				if len(run) > 1 {
					p.draw(through(run, smooth), nil, st)
				}
			}
		}
		p.markers(ly, ps)
	}
}

func (p *plotter) markers(ly *layer, ps *plotSeries) {
	points := overrides(ps.s)
	plain := p.marker(ly.g, ps.s, nil)
	for i, v := range ps.top {
		if math.IsNaN(v) || p.xa.values && math.IsNaN(ps.x[i]) {
			continue
		}
		m := plain
		if o := points[ps.index(i)]; o != nil && (o.Marker != nil || o.Format != nil) {
			m = p.marker(ly.g, ps.s, o)
		}
		if m != nil {
			x, y := p.position(ly.y, ps, i, v)
			p.drawMarker(m, x, y)
		}
	}
}

// spread returns the lowest and highest value of category i over the series.
func (ly *layer) spread(i int) (lo, hi float64, ok bool) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, ps := range ly.series {
		if i < len(ps.top) && !math.IsNaN(ps.top[i]) {
			lo, hi, ok = min(lo, ps.top[i]), max(hi, ps.top[i]), true
		}
	}
	return lo, hi, ok
}

func (p *plotter) highLow(ly *layer) {
	st := p.stroke(ly.g.LineFormat, p.el(elHighLowLine).line, 0.75)
	if st == nil {
		return
	}
	for i := range p.n {
		if lo, hi, ok := ly.spread(i); ok {
			x0, y0 := p.at(p.center(i), ly.y.frac(lo))
			x1, y1 := p.at(p.center(i), ly.y.frac(hi))
			p.segment(x0, y0, x1, y1, st)
		}
	}
}

// upDown draws the bars from the first series to the last: white where the
// value rose, dark where it fell.
func (p *plotter) upDown(ly *layer) {
	if len(ly.series) < 2 || p.n == 0 {
		return
	}
	first, last := ly.series[0], ly.series[len(ly.series)-1]
	width := 1 / float64(p.n) / (1 + float64(ly.g.GapWidth)/100)
	for i := range p.n {
		if i >= len(first.top) || i >= len(last.top) || math.IsNaN(first.top[i]) || math.IsNaN(last.top[i]) {
			continue
		}
		format, def := ly.g.UpBars, p.el(elUpBar)
		if last.top[i] < first.top[i] {
			format, def = ly.g.DownBars, p.el(elDownBar)
		}
		var fill drawing.Fill
		if format != nil {
			fill = format.Fill
		}
		x0, y0 := p.at(p.center(i)-float64(width/2), ly.y.frac(first.top[i]))
		x1, y1 := p.at(p.center(i)+float64(width/2), ly.y.frac(last.top[i]))
		p.rect(min(x0, x1), min(y0, y1), math.Abs(x1-x0), max(math.Abs(y1-y0), 0.5), p.paint(fill, def.fill), p.stroke(format, def.line, 0.75))
	}
}

// stock draws high-low lines with up and down bars, or with a tick to the left
// for the opening value and to the right for the closing one.
func (p *plotter) stock(ly *layer) {
	if ly.g.HighLowLines {
		p.highLow(ly)
	}
	if ly.g.UpDownBars {
		p.upDown(ly)
	}
	n := len(ly.series)
	for j, ps := range ly.series {
		if st := p.lineStroke(ly.g, ps.s); st != nil {
			for _, run := range p.runs(ly.y, ps) {
				p.draw(through(run, false), nil, st)
			}
		}
		if ps.s.Marker != nil {
			p.markers(ly, ps)
			continue
		}
		// High, low and close; or open, high, low and close.
		open, close := n >= 4 && j == n-4, n >= 3 && j == n-1
		if ly.g.UpDownBars || !open && !close {
			continue
		}
		st := p.el(elHighLowLine).line
		if st == nil {
			continue
		}
		st.Width = max(st.Width, 1.5)
		reach := 1 / float64(max(p.n, 1)) / 5
		if open {
			reach = -reach
		}
		for i, v := range ps.top {
			if !math.IsNaN(v) {
				x0, y0 := p.at(p.center(i), ly.y.frac(v))
				x1, y1 := p.at(p.center(i)+reach, ly.y.frac(v))
				p.segment(x0, y0, x1, y1, st)
			}
		}
	}
}

func (p *plotter) bubbles(ly *layer) {
	largest := 0.0
	for _, ps := range ly.series {
		if d := ps.s.BubbleSizes; d != nil {
			for _, v := range d.Numbers {
				largest = max(largest, math.Abs(v))
			}
		}
	}
	// The largest bubble is a quarter of the plot's smaller side across, at a
	// bubble scale of 100 %.
	full := min(p.r.Width, p.r.Height) / 8 * float64(ly.g.BubbleScale) / 100
	for _, ps := range ly.series {
		points := overrides(ps.s)
		for i, v := range ps.top {
			if math.IsNaN(v) || math.IsNaN(ps.x[i]) {
				continue
			}
			radius := full
			if d := ps.s.BubbleSizes; d != nil {
				radius = 0
				if i < len(d.Numbers) && d.Numbers[i] > 0 && largest > 0 {
					// 21.2.2.193: the size is the area of the bubble unless the
					// chart says it is the width.
					share := d.Numbers[i] / largest
					if !ly.g.SizeByWidth {
						share = math.Sqrt(share)
					}
					radius = float64(full * share)
				}
			}
			if radius <= 0 {
				continue
			}
			x, y := p.position(ly.y, ps, i, v)
			fill, stroke := p.styleOf(ly.g, ps.s, points[i], i)
			p.draw(circlePath(x, y, radius), fill, stroke)
		}
	}
}

// ---- surface ----

// surface draws the chart as seen from above: a cell between each pair of
// neighbouring categories and series, coloured by the band of the scale that
// its mean falls in.
func (l *layouter) surface(outer Rect) {
	g := l.c.Groups[0]
	series := orderedSeries(g)
	if len(series) == 0 {
		return
	}
	l.note("Surface charts are drawn seen from above.")
	var xAxis, yAxis *Axis
	for _, a := range l.c.Axes {
		switch a.Kind {
		case "category", "date":
			xAxis = a
		case "value":
			yAxis = a
		}
	}
	ticks := surfaceScale(yAxis, series).Ticks()
	cats := categoryNames(series)
	st := l.base
	line := l.lineHeight(st)
	nameWidth := 0.0
	for _, s := range series[:min(len(series), 256)] {
		nameWidth = max(nameWidth, l.width(seriesName(s), st))
	}
	nameWidth = min(nameWidth, outer.Width/3)
	// Half of the first category label stands out to the left.
	inset := 0.0
	if len(cats) > 0 {
		inset = min(l.width(cats[0], st)/2, outer.Width/8)
	}
	r := Rect{outer.X + inset, outer.Y, max(1, outer.Width-nameWidth-6-inset), max(1, outer.Height-line-6)}
	l.background(r)
	// One row or column of data is drawn as a band one cell wide.
	nx, ny := max(1, len(cats)-1), max(1, len(series)-1)
	if nx*ny > 100000 {
		l.note("The surface has too many points to draw.")
		return
	}
	at := func(i, j int) float64 {
		if v := series[min(j, len(series)-1)].value(min(i, len(cats)-1)); !math.IsNaN(v) {
			return v
		}
		return 0
	}
	cw, ch := r.Width/float64(nx), r.Height/float64(ny)
	grid := &Stroke{Color: l.c.scheme("tx1", 25000, 75000), Width: 0.5}
	for j := range ny {
		for i := range nx {
			mean := (at(i, j) + at(i+1, j) + at(i, j+1) + at(i+1, j+1)) / 4
			band, _ := slices.BinarySearch(ticks, mean)
			var fill *Paint
			var stroke *Stroke
			if g.Wireframe {
				stroke = grid
			} else {
				fill = l.bandPaint(g, max(band-1, 0), len(ticks)-1)
			}
			l.rect(r.X+float64(float64(i)*cw), r.bottom()-float64(float64(j+1)*ch), cw, ch, fill, stroke)
		}
	}
	if xAxis == nil || visible(xAxis) {
		step := r.Width / float64(max(len(cats)-1, 1))
		widest := 0.0
		for _, s := range cats[:min(len(cats), 500)] {
			widest = max(widest, l.width(s, st))
		}
		for i := 0; i < len(cats); i += LabelSkip(len(cats), step, widest) {
			l.text(cats[i], st, r.X+float64(float64(i)*step), r.bottom()+4+float64(line/2), 0)
		}
	}
	step := r.Height / float64(max(len(series)-1, 1))
	for j := 0; j < len(series); j += LabelSkip(len(series), step, line) {
		name := seriesName(series[j])
		l.text(name, st, r.right()+4+float64(l.width(name, st)/2), r.bottom()-float64(float64(j)*step), 0)
	}
}

// surfaceScale is the value scale of a surface chart, which also sets its
// bands: one between each pair of major ticks.
func surfaceScale(a *Axis, series []*Series) Scale {
	y := newAxisState(a, true)
	for _, s := range series {
		for i := range s.Values.Len() {
			y.include(s.value(i))
		}
	}
	if y.lo > y.hi {
		y.lo, y.hi = 0, 1
	}
	return scaleAxis(y.a, y.lo, y.hi, false, 8)
}

// bandPaint is the fill of the index-th of count bands of a surface chart.
func (l *layouter) bandPaint(g *Group, index, count int) *Paint {
	auto := &Paint{Color: l.color(index, count)}
	for _, b := range g.Bands {
		if b.Index == index && b.Format != nil {
			return l.paint(b.Format.Fill, auto)
		}
	}
	return auto
}

// bandEntries are the legend entries of a surface chart, which names its bands
// of values rather than its series.
func (l *layouter) bandEntries(g *Group) []entry {
	if len(g.Series) == 0 {
		return nil
	}
	var a *Axis
	for _, x := range l.c.Axes {
		if x.Kind == "value" {
			a = x
		}
	}
	ticks := surfaceScale(a, g.Series).Ticks()
	code := ""
	if a != nil && !a.SourceLinked {
		code = a.FormatCode
	}
	if code == "" && g.Series[0].Values != nil {
		code = g.Series[0].Values.FormatCode
	}
	var out []entry
	for i := 0; i+1 < len(ticks) && i < 512; i++ {
		fill := l.bandPaint(g, i, len(ticks)-1)
		e := entry{name: l.format(ticks[i], code) + "-" + l.format(ticks[i+1], code), fill: fill}
		if g.Wireframe && fill != nil {
			e.line, e.stroke = true, &Stroke{Color: fill.Color, Width: 0.75}
		}
		out = append(out, e)
	}
	return out
}
