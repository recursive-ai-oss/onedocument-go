package chart

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
)

// ---- waterfall ----

// waterfall runs the values up into a total; a subtotal point stands on zero
// and sets the total to its own value.
func (p *plotter) waterfall(ly *layer) {
	if len(ly.g.Series) == 0 {
		return
	}
	s := ly.g.Series[0]
	if s.Values != nil {
		ly.y.source = s.Values.FormatCode
	}
	subtotal := map[int]bool{}
	for _, o := range s.Points {
		subtotal[o.Index] = o.Subtotal
	}
	ps := &plotSeries{s: s, top: make([]float64, p.n), base: make([]float64, p.n), value: make([]float64, p.n)}
	total := 0.0
	for i := range p.n {
		v := s.value(i)
		ps.value[i] = v
		if math.IsNaN(v) {
			v = 0
			if subtotal[i] {
				v = total
			}
		}
		if subtotal[i] {
			ps.base[i], ps.top[i] = 0, v
		} else {
			ps.base[i], ps.top[i] = total, total+v
		}
		total = ps.top[i]
		ly.y.include(0, ps.base[i], ps.top[i])
	}
	ly.series = []*plotSeries{ps}
}

// column returns the box of category i that runs between two values.
func (p *plotter) column(y *axisState, i int, width, from, to float64) Rect {
	c := p.center(i)
	x0, y0 := p.at(c-float64(width/2), y.frac(from))
	x1, y1 := p.at(c+float64(width/2), y.frac(to))
	return Rect{min(x0, x1), min(y0, y1), math.Abs(x1 - x0), math.Abs(y1 - y0)}
}

func (p *plotter) drawWaterfall(ly *layer) {
	if len(ly.series) == 0 || p.n == 0 {
		return
	}
	ps := ly.series[0]
	s := ps.s
	points := overrides(s)
	width := 1 / float64(p.n) / (1 + float64(ly.g.GapWidth)/100)
	connector := p.el(elSeriesLine).line
	labels := newSeriesLabels(ly.g, s)
	for i := range ps.top {
		kind := 0
		if o := points[i]; o != nil && o.Subtotal {
			kind = 2
		} else if ps.top[i] < ps.base[i] {
			kind = 1
		}
		def := p.point(elDataPoint, kind, 3)
		var fill drawing.Fill
		format := s.Format
		if format != nil {
			fill = format.Fill
		}
		if o := points[i]; o != nil && o.Format != nil && o.Format.Fill.Kind != drawing.FillUnset {
			fill = o.Format.Fill
		}
		box := p.column(ly.y, i, width, ps.base[i], ps.top[i])
		p.rect(box.X, box.Y, box.Width, box.Height, p.paint(fill, def.fill), p.stroke(format, def.line, 0.75))
		if ly.g.ConnectorLines && connector != nil && i+1 < len(ps.top) {
			x0, y0 := p.at(p.center(i)+float64(width/2), ly.y.frac(ps.top[i]))
			x1, y1 := p.at(p.center(i+1)-float64(width/2), ly.y.frac(ps.top[i]))
			p.segment(x0, y0, x1, y1, connector)
		}
		if lb, _ := labels.at(i); lb != nil && !math.IsNaN(ps.value[i]) {
			lines := p.labelText(lb, s, p.category(i), ps.value[i], math.NaN())
			p.label(lines, p.textOf(elDataLabel, lb.Text), lb, box.X+float64(box.Width/2), box.Y, 0, -1)
		}
	}
}

// ---- histograms and Pareto charts ----

// maxBins bounds the columns of a histogram.
const maxBins = 1000

// histogram counts the values into bins, or adds them up by category. A Pareto
// chart sorts the columns and adds the line of the running share.
func (p *plotter) histogram(ly *layer) {
	g := ly.g
	if len(g.Series) == 0 {
		return
	}
	s := g.Series[0]
	var names []string
	var heights []float64
	byCategory := s.Categories.Len() > 0 && !s.Categories.Numeric && g.BinCount == 0 && g.BinSize == 0
	switch {
	case byCategory:
		index := map[string]int{}
		for i := range s.Categories.Len() {
			name := s.Categories.Strings[i]
			k, ok := index[name]
			if !ok {
				k = len(names)
				index[name] = k
				names, heights = append(names, name), append(heights, 0)
			}
			if v := s.value(i); !math.IsNaN(v) {
				heights[k] += v
			}
		}
	default:
		names, heights = bins(g, s)
	}
	if g.Type == Pareto {
		order := make([]int, len(heights))
		for i := range order {
			order[i] = i
		}
		slices.SortStableFunc(order, func(a, b int) int {
			switch {
			case heights[a] > heights[b]:
				return -1
			case heights[a] < heights[b]:
				return 1
			}
			return 0
		})
		sortedNames, sortedHeights := make([]string, len(order)), make([]float64, len(order))
		for i, k := range order {
			sortedNames[i], sortedHeights[i] = names[k], heights[k]
		}
		names, heights = sortedNames, sortedHeights
		// The line has its own axis, from 0 to 100 %.
		var axis *Axis
		values := 0
		for _, a := range p.c.Axes {
			if a.Kind == "value" {
				if values++; values == 2 {
					axis = a
				}
			}
		}
		if axis != nil && p.c.Extended {
			// Extended charts do not say where it crosses; it stands opposite.
			opposite := *axis
			opposite.Crosses = "max"
			axis = &opposite
		}
		share := newAxisState(axis, true)
		share.percent = true
		share.include(0, 1)
		p.ya = append(p.ya, share)
	}
	p.cats, p.n = names, len(names)
	ps := &plotSeries{s: s, top: heights, value: heights, base: make([]float64, len(heights))}
	for _, v := range heights {
		ly.y.include(0, v)
	}
	ly.series = []*plotSeries{ps}
}

// bins divides the numbers of a series into intervals.
func bins(g *Group, s *Series) ([]string, []float64) {
	var values []float64
	for i := range s.Values.Len() {
		if v := s.value(i); !math.IsNaN(v) && math.Abs(v) < 1e300 {
			values = append(values, v)
		}
	}
	if len(values) == 0 {
		return nil, nil
	}
	lo, hi := slices.Min(values), slices.Max(values)
	size := g.BinSize
	count := g.BinCount
	// The overflow and underflow bins take what lies beyond them.
	if g.Underflow.Set {
		lo = g.Underflow.Value
	}
	if g.Overflow.Set {
		hi = max(lo, g.Overflow.Value)
	}
	inner := count
	if g.Underflow.Set {
		inner--
	}
	if g.Overflow.Set {
		inner--
	}
	switch {
	case count > 0:
		inner = max(1, inner)
		size = (hi - lo) / float64(inner)
	case !(size > 0):
		// Scott's rule, which Excel uses for automatic bins.
		_, dev := meanDeviation(values)
		size = 3.5 * dev / math.Cbrt(float64(len(values)))
		if !(size > 0) {
			size = 1
		}
		fallthrough
	default:
		inner = int(max(1, min(maxBins, math.Ceil((hi-lo)/size-1e-9))))
	}
	if !(size > 0) {
		size, inner = 1, 1
	}
	inner = min(inner, maxBins)
	var names []string
	heights := make([]float64, inner)
	edge := func(i int) string { return general(round(lo + float64(float64(i)*size))) }
	for i := range inner {
		open, close := "(", "]"
		if g.IntervalClosedLeft {
			open, close = "[", ")"
			if i == inner-1 {
				close = "]"
			}
		} else if i == 0 {
			open = "["
		}
		names = append(names, open+edge(i)+", "+edge(i+1)+close)
	}
	var under, over float64
	for _, v := range values {
		switch {
		case g.Underflow.Set && v <= g.Underflow.Value:
			under++
			continue
		case g.Overflow.Set && v > g.Overflow.Value:
			over++
			continue
		}
		at := (v - lo) / size
		var i int
		if g.IntervalClosedLeft {
			i = int(math.Floor(at + 1e-9))
		} else {
			i = int(math.Ceil(at-1e-9)) - 1
		}
		heights[max(0, min(inner-1, i))]++
	}
	if g.Underflow.Set {
		names = append([]string{"≤" + general(g.Underflow.Value)}, names...)
		heights = append([]float64{under}, heights...)
	}
	if g.Overflow.Set {
		names = append(names, ">"+general(g.Overflow.Value))
		heights = append(heights, over)
	}
	return names, heights
}

func meanDeviation(v []float64) (mean, dev float64) {
	n := 0.0
	for _, x := range v {
		if !math.IsNaN(x) {
			mean += x
			n++
		}
	}
	if n == 0 {
		return 0, 0
	}
	mean /= n
	for _, x := range v {
		if !math.IsNaN(x) {
			dev += float64((x - mean) * (x - mean))
		}
	}
	if n < 2 {
		return mean, 0
	}
	return mean, math.Sqrt(dev / (n - 1))
}

func (p *plotter) drawHistogram(ly *layer) {
	if len(ly.series) == 0 || p.n == 0 {
		return
	}
	ps := ly.series[0]
	// A histogram's columns touch unless the axis asks for a gap.
	gap := float64(ly.g.GapWidth) / 100
	width := 1 / float64(p.n) / (1 + gap)
	border := &Stroke{Color: p.c.scheme("bg1", 0, 0), Width: 0.75}
	if st := p.stroke(ps.s.Format, nil, 0.75); st != nil {
		border = st
	}
	labels := newSeriesLabels(ly.g, ps.s)
	points := overrides(ps.s)
	for i := range ps.top {
		box := p.column(ly.y, i, width, 0, ps.top[i])
		p.rect(box.X, box.Y, box.Width, box.Height, p.pointFill(ps.s, points, i, ps.s.Index), border)
		if lb, _ := labels.at(i); lb != nil {
			p.label(p.labelText(lb, ps.s, p.category(i), ps.top[i], math.NaN()), p.textOf(elDataLabel, lb.Text), lb, box.X+float64(box.Width/2), box.Y, 0, -1)
		}
	}
}

func (p *plotter) paretoLine(ly *layer) {
	if len(ly.series) == 0 || p.n == 0 || len(p.ya) < 2 {
		return
	}
	share := p.ya[len(p.ya)-1]
	ps := ly.series[0]
	total := 0.0
	for _, v := range ps.top {
		total += max(v, 0)
	}
	if !(total > 0) {
		return
	}
	var pts []Pos
	sum := 0.0
	for i := range ps.top {
		sum += max(ps.top[i], 0)
		x, y := p.at(p.center(i), share.frac(sum/total))
		pts = append(pts, Pos{x, y})
	}
	p.draw(through(pts, false), nil, p.stroke(ly.g.ParetoFormat, p.point(elDataPointLine, 1, 2).line, 2.25))
}

// ---- box and whisker ----

type boxStats struct {
	category, series    int
	low, q1, median, q3 float64
	high, mean          float64
	outliers, inner     []float64
}

// quantile returns the q quantile of sorted values, by the exclusive or the
// inclusive method of the QUARTILE functions.
func quantile(v []float64, q float64, exclusive bool) float64 {
	n := len(v)
	at := q * float64(n-1)
	if exclusive {
		at = float64(q*float64(n+1)) - 1
	}
	at = max(0, min(float64(n-1), at))
	i := int(at)
	if i+1 >= n {
		return v[n-1]
	}
	return v[i] + float64((at-float64(i))*(v[i+1]-v[i]))
}

func (p *plotter) boxWhisker(ly *layer) {
	var names []string
	index := map[string]int{}
	for si, s := range ly.g.Series {
		values := map[int][]float64{}
		var seen []int
		for i := range s.Values.Len() {
			name := ""
			if d := s.Categories; d != nil && i < len(d.Strings) {
				name = d.Strings[i]
			}
			k, ok := index[name]
			if !ok {
				k = len(names)
				index[name] = k
				names = append(names, name)
			}
			if v := s.value(i); !math.IsNaN(v) {
				if values[k] == nil {
					seen = append(seen, k)
				}
				values[k] = append(values[k], v)
			}
		}
		slices.Sort(seen)
		for _, k := range seen {
			v := values[k]
			slices.Sort(v)
			b := boxStats{category: k, series: si,
				q1:     quantile(v, 0.25, ly.g.ExclusiveQuartiles),
				median: quantile(v, 0.5, ly.g.ExclusiveQuartiles),
				q3:     quantile(v, 0.75, ly.g.ExclusiveQuartiles)}
			b.mean, _ = meanDeviation(v)
			// Whiskers reach the furthest values within one and a half times
			// the box's height.
			reach := float64(1.5 * (b.q3 - b.q1))
			b.low, b.high = b.q1, b.q3
			for _, x := range v {
				if x < b.q1-reach || x > b.q3+reach {
					b.outliers = append(b.outliers, x)
					continue
				}
				b.low, b.high = min(b.low, x), max(b.high, x)
				b.inner = append(b.inner, x)
			}
			ly.boxes = append(ly.boxes, b)
			ly.y.include(v[0], v[len(v)-1])
		}
	}
	p.cats, p.n = names, len(names)
}

func (p *plotter) drawBoxes(ly *layer) {
	g := ly.g
	n := len(g.Series)
	if n == 0 || p.n == 0 {
		return
	}
	slot := 1 / float64(p.n)
	width := slot / (float64(n) + float64(g.GapWidth)/100)
	line := p.c.scheme("tx1", 75000, 25000)
	for _, b := range ly.boxes {
		s := g.Series[b.series]
		c := p.center(b.category) + float64((float64(b.series)-float64(float64(n-1)/2))*width)
		def := p.point(elDataPoint, b.series, n)
		var fill drawing.Fill
		if s.Format != nil {
			fill = s.Format.Fill
		}
		paint := p.paint(fill, def.fill)
		st := p.stroke(s.Format, &Stroke{Color: line, Width: 0.75}, 0.75)
		if st == nil {
			st = &Stroke{Color: line, Width: 0.75}
		}
		point := func(dx, v float64) (float64, float64) { return p.at(c+float64(dx*width), ly.y.frac(v)) }
		segment := func(dx0, v0, dx1, v1 float64) {
			x0, y0 := point(dx0, v0)
			x1, y1 := point(dx1, v1)
			p.segment(x0, y0, x1, y1, st)
		}
		segment(0, b.q3, 0, b.high)
		segment(0, b.q1, 0, b.low)
		segment(-0.25, b.high, 0.25, b.high)
		segment(-0.25, b.low, 0.25, b.low)
		x0, y0 := point(-0.45, b.q1)
		x1, y1 := point(0.45, b.q3)
		p.rect(min(x0, x1), min(y0, y1), math.Abs(x1-x0), max(math.Abs(y1-y0), 0.5), paint, st)
		segment(-0.45, b.median, 0.45, b.median)
		dot := &markerStyle{symbol: "circle", size: 4, fill: paint, stroke: st}
		if g.Outliers {
			for _, v := range b.outliers {
				x, y := point(0, v)
				p.drawMarker(dot, x, y)
			}
		}
		if g.InnerPoints {
			for _, v := range b.inner {
				x, y := point(0, v)
				p.drawMarker(dot, x, y)
			}
		}
		if g.MeanMarker {
			x, y := point(0, b.mean)
			p.drawMarker(&markerStyle{symbol: "x", size: 6, stroke: st}, x, y)
		}
	}
}

// ---- error bars ----

// errorAmounts returns how far the bar of point i reaches below and above.
// values are those the bars stand on; index maps one of them to the point of
// the series, which custom amounts are given for.
func errorAmounts(b *ErrorBars, values []float64, index func(int) int) (minus, plus func(i int) float64) {
	one := func(custom []float64) func(int) float64 {
		var fixed float64
		switch b.ValueType {
		case "cust":
			return func(i int) float64 {
				if i = index(i); i >= 0 && i < len(custom) && !math.IsNaN(custom[i]) {
					return custom[i]
				}
				return 0
			}
		case "percentage":
			return func(i int) float64 {
				if i < len(values) && !math.IsNaN(values[i]) {
					return math.Abs(values[i]) * b.Value / 100
				}
				return 0
			}
		case "stdDev":
			_, d := meanDeviation(values)
			fixed = d * b.Value
		case "stdErr":
			n := 0
			for _, v := range values {
				if !math.IsNaN(v) {
					n++
				}
			}
			if _, d := meanDeviation(values); n > 0 {
				fixed = d / math.Sqrt(float64(n))
			}
		default:
			fixed = b.Value
		}
		return func(int) float64 { return fixed }
	}
	zero := func(int) float64 { return 0 }
	minus, plus = one(b.Minus), one(b.Plus)
	switch b.BarType {
	case "plus":
		minus = zero
	case "minus":
		plus = zero
	}
	return minus, plus
}

func (p *plotter) errorBars(ly *layer) {
	switch ly.g.Type {
	case Line, Scatter, Bubble, Area, Column, Bar:
	default:
		return
	}
	bars := ly.g.Type == Column || ly.g.Type == Bar
	for j, ps := range ly.series {
		for _, b := range ps.s.ErrorBars {
			st := p.stroke(b.Format, p.el(elErrorBar).line, 0.75)
			if st == nil {
				continue
			}
			// Bars across x belong to scatter and bubble charts.
			across := b.Direction == "x" && p.xa.values
			values := ps.value
			if across {
				values = ps.x
			}
			minus, plus := errorAmounts(b, values, ps.index)
			for i, v := range ps.top {
				if math.IsNaN(v) || p.xa.values && math.IsNaN(ps.x[i]) {
					continue
				}
				x, y := p.position(ly.y, ps, i, v)
				if bars && p.n > 0 {
					// The bar stands on its column, not the category's middle.
					x, y = p.at(p.barCenter(ly, j, i), ly.y.frac(v))
				}
				end := func(amount float64) {
					if !(amount > 0) {
						return
					}
					var ex, ey float64
					if across {
						ex, ey = p.at(p.xa.frac(ps.x[i]+amount), ly.y.frac(v))
					} else if bars && p.n > 0 {
						ex, ey = p.at(p.barCenter(ly, j, i), ly.y.frac(v+amount))
					} else {
						ex, ey = p.position(ly.y, ps, i, v+amount)
					}
					p.segment(x, y, ex, ey, st)
					if b.EndCap {
						if across != p.horizontal {
							p.segment(ex, ey-3, ex, ey+3, st)
						} else {
							p.segment(ex-3, ey, ex+3, ey, st)
						}
					}
				}
				down, up := minus(i), plus(i)
				end(up)
				if across {
					if down > 0 {
						ex, ey := p.at(p.xa.frac(ps.x[i]-down), ly.y.frac(v))
						p.segment(x, y, ex, ey, st)
						if b.EndCap {
							p.segment(ex, ey-3, ex, ey+3, st)
						}
					}
				} else if down > 0 {
					end2 := v - down
					var ex, ey float64
					if bars && p.n > 0 {
						ex, ey = p.at(p.barCenter(ly, j, i), ly.y.frac(end2))
					} else {
						ex, ey = p.position(ly.y, ps, i, end2)
					}
					p.segment(x, y, ex, ey, st)
					if b.EndCap {
						if p.horizontal {
							p.segment(ex, ey-3, ex, ey+3, st)
						} else {
							p.segment(ex-3, ey, ex+3, ey, st)
						}
					}
				}
			}
		}
	}
}

// barCenter is the fraction of the middle of the column of series j in
// category i.
func (p *plotter) barCenter(ly *layer, j, i int) float64 {
	slots, overlap := len(ly.series), float64(ly.g.Overlap)/100
	if ly.g.Grouping != Standard {
		slots, overlap, j = 1, 0, 0
	}
	slot := 1 / float64(p.n)
	gap := float64(ly.g.GapWidth) / 100
	width := slot / (float64(slots) - float64(float64(slots-1)*overlap) + gap)
	at := float64(float64(i)*slot) + float64(float64(width*gap)/2) + float64(float64(float64(j)*width)*(1-overlap)) + float64(width/2)
	if p.xa.a.Reverse {
		return 1 - at
	}
	return at
}

// ---- trendlines ----

var trendWords = map[string]string{"linear": "Linear", "log": "Log.", "exp": "Expon.", "power": "Power", "poly": "Poly."}

func trendName(t *Trendline, s *Series) string {
	if t.Name != "" {
		return t.Name
	}
	if t.Type == "movingAvg" {
		return strconv.Itoa(t.Period) + " per. Mov. Avg. (" + seriesName(s) + ")"
	}
	return trendWords[t.Type] + " (" + seriesName(s) + ")"
}

// fit is a least squares curve through points.
type fit struct {
	at       func(x float64) float64
	equation string
	r2       float64
}

// polynomial fits y = c0 + c1 u + … over u = (x - centre) / scale.
func polynomial(x, y []float64, order int, intercept drawing.Opt[float64]) (coefficients []float64, ok bool) {
	n := order + 1
	first := 0
	if intercept.Set {
		first = 1
	}
	var m [7][8]float64
	for k := range x {
		var powers [13]float64
		powers[0] = 1
		for i := 1; i <= 2*order; i++ {
			powers[i] = powers[i-1] * x[k]
		}
		v := y[k]
		if intercept.Set {
			v -= intercept.Value
		}
		for i := first; i < n; i++ {
			for j := first; j < n; j++ {
				m[i][j] += powers[i+j]
			}
			m[i][n] += float64(powers[i] * v)
		}
	}
	// Gaussian elimination with partial pivoting.
	for col := first; col < n; col++ {
		best := col
		for row := col + 1; row < n; row++ {
			if math.Abs(m[row][col]) > math.Abs(m[best][col]) {
				best = row
			}
		}
		m[col], m[best] = m[best], m[col]
		if !(math.Abs(m[col][col]) > 1e-12) {
			return nil, false
		}
		for row := first; row < n; row++ {
			if row == col {
				continue
			}
			f := m[row][col] / m[col][col]
			for j := col; j <= n; j++ {
				m[row][j] -= float64(f * m[col][j])
			}
		}
	}
	coefficients = make([]float64, n)
	for i := first; i < n; i++ {
		coefficients[i] = m[i][n] / m[i][i]
	}
	if intercept.Set {
		coefficients[0] = intercept.Value
	}
	return coefficients, true
}

func evaluate(c []float64, x float64) float64 {
	v := 0.0
	for i := len(c) - 1; i >= 0; i-- {
		v = float64(v*x) + c[i]
	}
	return v
}

func short(v float64) string { return strconv.FormatFloat(v, 'g', 4, 64) }

// fitTrend fits the curve a trendline asks for to the points.
func fitTrend(t *Trendline, x, y []float64) (fit, bool) {
	var fx, fy []float64
	for i := range x {
		u, v := x[i], y[i]
		switch t.Type {
		case "log":
			if u <= 0 {
				continue
			}
			u = math.Log(u)
		case "exp":
			if v <= 0 {
				continue
			}
			v = math.Log(v)
		case "power":
			if u <= 0 || v <= 0 {
				continue
			}
			u, v = math.Log(u), math.Log(v)
		}
		fx, fy = append(fx, u), append(fy, v)
	}
	order := 1
	if t.Type == "poly" {
		order = max(2, min(6, t.Order))
	}
	if len(fx) < order+1 {
		return fit{}, false
	}
	intercept := t.Intercept
	if intercept.Set {
		switch t.Type {
		case "exp":
			if intercept.Value <= 0 {
				intercept.Set = false
			}
			intercept.Value = math.Log(intercept.Value)
		case "log", "power":
			intercept.Set = false
		}
	}
	// Fitting about the middle keeps the powers of large x in range.
	centre, scale := 0.0, 1.0
	if t.Type == "poly" && !intercept.Set {
		centre = (slices.Min(fx) + slices.Max(fx)) / 2
		scale = max(1e-12, (slices.Max(fx)-slices.Min(fx))/2)
	}
	u := make([]float64, len(fx))
	for i := range fx {
		u[i] = (fx[i] - centre) / scale
	}
	c, ok := polynomial(u, fy, order, intercept)
	if !ok {
		return fit{}, false
	}
	line := func(v float64) float64 { return evaluate(c, (v-centre)/scale) }
	mean, _ := meanDeviation(fy)
	var rest, total float64
	for i := range fx {
		e := fy[i] - line(fx[i])
		rest += float64(e * e)
		total += float64((fy[i] - mean) * (fy[i] - mean))
	}
	out := fit{r2: 1}
	if total > 0 {
		out.r2 = 1 - rest/total
	}
	signed := func(v float64) string {
		if v < 0 {
			return " - " + short(-v)
		}
		return " + " + short(v)
	}
	switch t.Type {
	case "log":
		out.at = func(v float64) float64 {
			if v <= 0 {
				return math.NaN()
			}
			return line(math.Log(v))
		}
		out.equation = "y = " + short(c[1]) + "ln(x)" + signed(c[0])
	case "exp":
		out.at = func(v float64) float64 { return math.Exp(line(v)) }
		out.equation = "y = " + short(math.Exp(c[0])) + "e^(" + short(c[1]) + "x)"
	case "power":
		out.at = func(v float64) float64 {
			if v <= 0 {
				return math.NaN()
			}
			return math.Exp(line(math.Log(v)))
		}
		out.equation = "y = " + short(math.Exp(c[0])) + "x^" + short(c[1])
	case "poly":
		out.at = line
		// The coefficients of x, expanded from those of the centred variable.
		full := make([]float64, len(c))
		basis := []float64{1}
		for _, k := range c {
			for i, b := range basis {
				full[i] += float64(k * b)
			}
			next := make([]float64, len(basis)+1)
			for i, b := range basis {
				next[i] -= b * centre / scale
				next[i+1] += b / scale
			}
			basis = next
		}
		var b strings.Builder
		b.WriteString("y = " + short(full[order]) + "x^" + strconv.Itoa(order))
		for i := order - 1; i >= 0; i-- {
			b.WriteString(signed(full[i]))
			if i > 1 {
				b.WriteString("x^" + strconv.Itoa(i))
			} else if i == 1 {
				b.WriteString("x")
			}
		}
		out.equation = b.String()
	default:
		out.at = line
		out.equation = "y = " + short(c[1]) + "x" + signed(c[0])
	}
	return out, true
}

func (p *plotter) trendlines(ly *layer) {
	switch ly.g.Type {
	case Line, Scatter, Column, Bar, Area, Bubble:
	default:
		return
	}
	for _, ps := range ly.series {
		if len(ps.s.Trendlines) == 0 {
			continue
		}
		var x, y []float64
		for i, v := range ps.value {
			u := float64(i + 1)
			if p.xa.values {
				u = ps.x[i]
			}
			if !math.IsNaN(u) && !math.IsNaN(v) {
				x, y = append(x, u), append(y, v)
			}
		}
		if len(x) < 2 {
			continue
		}
		place := func(u, v float64) (Pos, bool) {
			if math.IsNaN(v) || ly.y.scale.LogBase > 0 && v <= 0 {
				return Pos{}, false
			}
			var f float64
			switch {
			case p.xa.values:
				f = p.xa.frac(u)
			case p.n > 0:
				// Categories are numbered from 1; the line may reach into the
				// half slot at either end.
				step := p.center(min(1, p.n-1)) - p.center(0)
				if p.n == 1 {
					step = 0
				}
				f = p.center(0) + float64((u-1)*step)
			}
			// What lies outside the plot is not drawn.
			if at := ly.y.scale.Position(v); f < -1e-9 || f > 1+1e-9 || at < -1e-9 || at > 1+1e-9 {
				return Pos{}, false
			}
			px, py := p.at(f, ly.y.frac(v))
			return Pos{px, py}, true
		}
		auto := &Stroke{Color: p.color(ps.s.Index, p.nseries), Width: 1.5}
		for _, t := range ps.s.Trendlines {
			st := p.stroke(t.Format, auto, 1.5)
			if st != nil && (t.Format == nil || !t.Format.HasLine) {
				st.Dash = []float64{1.5, 3}
			}
			var pts []Pos
			var equation []string
			if t.Type == "movingAvg" {
				period := max(2, t.Period)
				sum := 0.0
				for i, v := range y {
					sum += v
					if i >= period {
						sum -= y[i-period]
					}
					if i < period-1 {
						continue
					}
					if q, ok := place(x[i], sum/float64(period)); ok {
						pts = append(pts, q)
					}
				}
			} else {
				f, ok := fitTrend(t, x, y)
				if !ok {
					continue
				}
				lo, hi := slices.Min(x)-t.Backward, slices.Max(x)+t.Forward
				for i := range 65 {
					u := lo + float64(float64((hi-lo)*float64(i))/64)
					if q, ok := place(u, f.at(u)); ok {
						pts = append(pts, q)
					}
				}
				if t.ShowEquation {
					equation = append(equation, f.equation)
				}
				if t.ShowRSquared {
					equation = append(equation, "R² = "+short(f.r2))
				}
			}
			if st == nil || len(pts) < 2 {
				continue
			}
			p.draw(through(pts, false), nil, st)
			if len(equation) > 0 {
				end := pts[len(pts)-1]
				text := p.textOf(elTrendlineLabel, nil)
				w, h := p.block(equation, text)
				p.lines(equation, text, max(p.r.X+float64(w/2), end.X-float64(w/2)), max(p.r.Y, end.Y-h-4))
			}
		}
	}
}
