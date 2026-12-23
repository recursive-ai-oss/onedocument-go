package chart

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/numfmt"
)

func itoa(i int) string { return strconv.Itoa(i) }

// format writes v in a number format code; an unusable code is General.
func (l *layouter) format(v float64, code string) string {
	f, ok := l.formats[code]
	if !ok {
		f, _ = numfmt.Parse(code)
		if f == nil {
			f = generalFormat
		}
		l.formats[code] = f
	}
	s, _ := f.FormatNumber(v, numfmt.Options{})
	return s
}

// axisState is one axis of the plot while it is laid out.
type axisState struct {
	a *Axis
	// values reports a numbered axis; otherwise it holds categories.
	values  bool
	lo, hi  float64
	percent bool
	source  string // the number format of the data
	scale   Scale

	// Where the labels and title go: -1 the low side of the other direction
	// (left or bottom), 1 the high side, 0 inside the plot.
	side   int
	labels []string
}

func newAxisState(a *Axis, values bool) *axisState {
	if a == nil {
		a = &Axis{Crosses: "autoZero", CrossBetween: "between", LabelPosition: "nextTo", MajorTickMark: "none", Hidden: true}
	}
	return &axisState{a: a, values: values, lo: math.Inf(1), hi: math.Inf(-1)}
}

func (s *axisState) include(v ...float64) {
	for _, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) || s.a.LogBase.Set && x <= 0 {
			continue
		}
		s.lo, s.hi = min(s.lo, x), max(s.hi, x)
	}
}

// frac is where v lies along the axis, from its low end on the page, kept
// inside the plot.
func (s *axisState) frac(v float64) float64 {
	f := max(0, min(1, s.scale.Position(v)))
	if s.a.Reverse {
		return 1 - f
	}
	return f
}

type plotter struct {
	*layouter
	r          Rect
	horizontal bool
	// n is the number of categories; between places them between the ticks.
	n       int
	between bool
	cats    []string
	xa      *axisState // the category axis, or the x axis of a scatter chart
	ya      []*axisState
	layers  []*layer
	// date is set for a date axis, whose categories are its places; labelled
	// are the places that carry a label and a major tick.
	date     *dateScale
	labelled []int
	table    *dataTable
}

// layer is a group of the chart against its value axis.
type layer struct {
	g      *Group
	y      *axisState
	series []*plotSeries
	// extra carries what particular chart types compute.
	boxes []boxStats
}

// plotSeries is a series with the values it plots. For category charts index i
// of each slice is category i.
type plotSeries struct {
	s *Series
	// x is the position of scatter and bubble points.
	x []float64
	// top is where each point is drawn and base where it starts when it is
	// stacked; value is the value itself.
	top, base, value []float64
	// source maps a plotted point to its index in the series.
	source []int
}

func (ps *plotSeries) index(i int) int {
	if ps.source != nil {
		return ps.source[i]
	}
	return i
}

// across returns the page coordinate, along the category direction, of a
// fraction of it.
func (p *plotter) across(f float64) float64 {
	if p.horizontal {
		return p.r.bottom() - float64(f*p.r.Height)
	}
	return p.r.X + float64(f*p.r.Width)
}

// along returns the page coordinate, along the value direction, of a fraction
// of it.
func (p *plotter) along(f float64) float64 {
	if p.horizontal {
		return p.r.X + float64(f*p.r.Width)
	}
	return p.r.bottom() - float64(f*p.r.Height)
}

// at is the point of the plot at a fraction of each direction.
func (p *plotter) at(cat, val float64) (x, y float64) {
	if p.horizontal {
		return p.along(val), p.across(cat)
	}
	return p.across(cat), p.along(val)
}

// center is the fraction of the middle of category i.
func (p *plotter) center(i int) float64 {
	var f float64
	switch {
	case p.between || p.n < 2:
		f = (float64(i) + 0.5) / float64(max(p.n, 1))
	default:
		f = float64(i) / float64(p.n-1)
	}
	if p.xa.a.Reverse {
		return 1 - f
	}
	return f
}

// position is the page position of value v at category i, or at x on a chart
// with a numbered x axis.
func (p *plotter) position(y *axisState, ps *plotSeries, i int, v float64) (float64, float64) {
	if p.xa.values {
		return p.at(p.xa.frac(ps.x[i]), y.frac(v))
	}
	return p.at(p.center(i), y.frac(v))
}

// cross is the value at which the category axis crosses a value axis, where
// bars and areas start.
func (p *plotter) cross(y *axisState) float64 {
	return crossing(y, p.xa.a)
}

// crossing is where axis other crosses the values of axis s.
func crossing(s *axisState, other *Axis) float64 {
	switch {
	case other.CrossesAt.Set:
		return max(s.scale.Min, min(s.scale.Max, other.CrossesAt.Value))
	case other.Crosses == "max":
		return s.scale.Max
	case other.Crosses == "min" || s.scale.LogBase > 0:
		return s.scale.Min
	}
	return max(s.scale.Min, min(s.scale.Max, 0))
}

func (c *Chart) axis(ids []int, want func(*Axis) bool) *Axis {
	for _, id := range ids {
		for _, a := range c.Axes {
			if a.ID == id && want(a) {
				return a
			}
		}
	}
	return nil
}

func horizontalAxis(a *Axis) bool { return a.Position == "bottom" || a.Position == "top" }

// pair returns the x and y axes of a group.
func (c *Chart) pair(g *Group) (x, y *Axis) {
	if c.Extended {
		for _, a := range c.Axes {
			switch {
			case a.Kind == "category" && x == nil:
				x = a
			case a.Kind == "value" && y == nil:
				y = a
			}
		}
		return x, y
	}
	if g.Type == Scatter || g.Type == Bubble {
		x = c.axis(g.AxisIDs, horizontalAxis)
		y = c.axis(g.AxisIDs, func(a *Axis) bool { return a != x && a.Kind != "series" })
		return x, y
	}
	x = c.axis(g.AxisIDs, func(a *Axis) bool { return a.Kind == "category" || a.Kind == "date" })
	y = c.axis(g.AxisIDs, func(a *Axis) bool { return a.Kind == "value" })
	return x, y
}

func (l *layouter) newPlotter() *plotter {
	p := &plotter{layouter: l, between: true}
	c := l.c
	xy := c.Groups[0].Type == Scatter || c.Groups[0].Type == Bubble
	var series []*Series
	for _, g := range c.Groups {
		series = append(series, g.Series...)
		p.horizontal = p.horizontal || g.Type == Bar
	}
	var y0 *axisState
	for _, g := range c.Groups {
		xAxis, yAxis := c.pair(g)
		if p.xa == nil {
			p.xa = newAxisState(xAxis, xy)
			if !xy {
				if p.xa.a.Kind == "date" {
					p.date = l.newDateScale(p.xa.a, series)
				}
				if d := p.date; d != nil {
					p.cats, p.n, p.labelled = l.dateLabels(d, p.xa.a, series), d.n, d.major
				} else {
					p.cats = l.categories(series, p.xa.a)
					p.n = len(p.cats)
				}
			}
		}
		var y *axisState
		for _, have := range p.ya {
			if have.a == yAxis || yAxis == nil {
				y = have
				break
			}
		}
		if y == nil {
			y = newAxisState(yAxis, true)
			p.ya = append(p.ya, y)
		}
		if y0 == nil {
			y0 = y
		}
		p.layers = append(p.layers, &layer{g: g, y: y})
	}
	if !xy && y0 != nil && y0.a.CrossBetween == "midCat" && !slices.ContainsFunc(c.Groups, func(g *Group) bool {
		return g.Type == Column || g.Type == Bar || g.Type == Stock
	}) {
		p.between = false
	}
	// The columns of a data table stand under the categories.
	p.between = p.between || c.DataTable && !xy
	for _, ly := range p.layers {
		p.prepare(ly)
	}
	return p
}

// categories labels the categories, formatting numbers as the axis or the data
// say.
func (l *layouter) categories(series []*Series, a *Axis) []string {
	names := categoryNames(series)
	for _, s := range series {
		if d := s.Categories; d.Len() > 0 {
			if d.Numeric {
				code := d.FormatCode
				if a.FormatCode != "" && !a.SourceLinked {
					code = a.FormatCode
				}
				for i, v := range d.Numbers {
					if code != "" && !math.IsNaN(v) {
						names[i] = l.format(v, code)
					}
				}
			}
			break
		}
	}
	return names
}

// plotted is what a missing value is drawn as.
func (p *plotter) plotted(v float64) float64 {
	if math.IsNaN(v) && p.c.Blanks == BlanksZero {
		return 0
	}
	return v
}

// prepare computes what the series of a layer plot and the range it needs.
func (p *plotter) prepare(ly *layer) {
	g := ly.g
	switch g.Type {
	case Histogram, Pareto:
		p.histogram(ly)
		return
	case Waterfall:
		p.waterfall(ly)
		return
	case BoxWhisker:
		p.boxWhisker(ly)
		return
	case Surface:
		return
	}
	stacked := g.Grouping != Standard
	var up, down, total []float64
	if stacked {
		up, down, total = make([]float64, p.n), make([]float64, p.n), make([]float64, p.n)
		for _, s := range g.Series {
			n := s.Values.Len()
			if p.date != nil {
				n = p.date.n
			}
			for i := range min(n, p.n) {
				k := i
				if p.date != nil {
					k = p.date.source[i]
				}
				if v := s.value(k); !math.IsNaN(v) {
					total[i] += math.Abs(v)
				}
			}
		}
	}
	ly.y.percent = ly.y.percent || g.Grouping == PercentStacked
	for _, s := range orderedSeries(g) {
		if ly.y.source == "" && s.Values != nil {
			ly.y.source = s.Values.FormatCode
		}
		n := s.Values.Len()
		ps := &plotSeries{s: s}
		if p.date != nil {
			ps.source, n = p.date.source, p.date.n
		}
		if p.xa.values {
			ps.x = make([]float64, n)
			for i := range n {
				ps.x[i] = float64(i + 1)
				if x := s.XValues; x != nil && x.Numeric {
					ps.x[i] = math.NaN()
					if i < len(x.Numbers) {
						ps.x[i] = x.Numbers[i]
					}
				}
				p.xa.include(ps.x[i])
				if p.xa.source == "" && s.XValues != nil {
					p.xa.source = s.XValues.FormatCode
				}
			}
		}
		ps.value, ps.top, ps.base = make([]float64, n), make([]float64, n), make([]float64, n)
		for i := range n {
			k := ps.index(i)
			v := s.value(k)
			ps.value[i], ps.base[i] = v, math.NaN()
			// A date without a point is not a blank value: a line runs past it,
			// and only an area falls to zero.
			if k < 0 && g.Type == Line {
				ps.top[i] = math.NaN()
				continue
			}
			if !stacked || p.xa.values {
				ps.top[i] = p.plotted(v)
				ly.y.include(ps.top[i])
				continue
			}
			if math.IsNaN(v) {
				v = 0
			}
			if g.Grouping == PercentStacked {
				if total[i] != 0 {
					v /= total[i]
				}
			}
			sum := &up[i]
			if v < 0 && (g.Type == Column || g.Type == Bar) {
				sum = &down[i]
			}
			ps.base[i] = *sum
			*sum += v
			ps.top[i] = *sum
			ly.y.include(ps.base[i], ps.top[i])
		}
		for _, b := range s.ErrorBars {
			if b.Direction == "y" || p.horizontal {
				minus, plus := errorAmounts(b, ps.value, ps.index)
				for i := range ps.top {
					ly.y.include(ps.top[i]-minus(i), ps.top[i]+plus(i))
				}
			}
		}
		ly.series = append(ly.series, ps)
	}
}

// ---- layout of the axes ----

const tick = 4

// intervals is how many major units suit an axis of the given length.
func intervals(length, each float64) int {
	return int(max(2, min(10, length/max(each, 1))))
}

func (p *plotter) scaleAxes() {
	for _, y := range p.ya {
		if y.lo > y.hi {
			y.lo, y.hi = 0, 1
		}
		// Excel divides a value axis into as many as ten intervals, each at
		// least a little longer than a line of its labels is high.
		each := float64(p.lineHeight(p.base) * 1.05)
		length := p.r.Height
		if p.horizontal {
			each, length = float64(p.base.size*4), p.r.Width
		}
		y.scale = scaleAxis(y.a, y.lo, y.hi, y.percent, intervals(length, each))
		p.tickLabels(y)
	}
	if x := p.xa; x.values {
		if x.lo > x.hi {
			x.lo, x.hi = 0, 1
		}
		x.scale = scaleAxis(x.a, x.lo, x.hi, false, intervals(p.r.Width, float64(p.base.size*4)))
		p.tickLabels(x)
	}
}

var displayUnits = map[string]float64{
	"hundreds": 1e2, "thousands": 1e3, "tenThousands": 1e4, "hundredThousands": 1e5, "millions": 1e6,
	"tenMillions": 1e7, "hundredMillions": 1e8, "billions": 1e9, "trillions": 1e12,
}

// tickLabels writes the tick labels of a numbered axis.
func (p *plotter) tickLabels(s *axisState) {
	code := s.a.FormatCode
	if code == "" || s.a.SourceLinked && s.source != "" {
		code = s.source
	}
	if s.percent && (s.a.FormatCode == "" || s.a.SourceLinked) {
		code = "0%"
	}
	unit, ok := displayUnits[s.a.DisplayUnit]
	if !ok {
		unit, ok = number(s.a.DisplayUnit)
		if !ok || unit <= 0 {
			unit = 1
		}
	}
	s.labels = nil
	for _, v := range s.scale.Ticks() {
		s.labels = append(s.labels, p.format(v/unit, code))
	}
}

// visible reports that an axis shows its tick labels.
func visible(a *Axis) bool { return !a.Hidden && a.LabelPosition != "none" }

// sideAt chooses the side of the plot that labels stand on, given where the
// axis line crosses the other direction.
func sideAt(a *Axis, frac float64, lowEnd bool) int {
	low, high := -1, 1
	if !lowEnd { // the other axis runs backwards
		low, high = 1, -1
	}
	switch a.LabelPosition {
	case "low":
		return low
	case "high":
		return high
	}
	switch {
	case frac <= 0.02:
		return -1
	case frac >= 0.98:
		return 1
	}
	return 0
}

// lineFrac is where the line of an axis lies along the other direction.
func (p *plotter) lineFrac(s *axisState) float64 {
	if s == p.xa {
		return p.ya[0].frac(p.cross(p.ya[0]))
	}
	x := p.xa
	if x.values {
		return x.frac(crossing(x, s.a))
	}
	high := s.a.Crosses == "max"
	if s.a.CrossesAt.Set {
		high = s.a.CrossesAt.Value >= float64(p.n)
		if p.date != nil {
			// On a date axis the value is a date.
			high = s.a.CrossesAt.Value >= float64(x.a.lastDay(p.date))
		}
	}
	if high != x.a.Reverse {
		return 1
	}
	return 0
}

func (p *plotter) sides() {
	p.xa.side = sideAt(p.xa.a, p.lineFrac(p.xa), !p.ya[0].a.Reverse)
	for i, y := range p.ya {
		y.side = sideAt(y.a, p.lineFrac(y), !p.xa.a.Reverse)
		if y.side == 0 && i > 0 {
			y.side = 1
		}
	}
}

// categoryLabels is how the labels of a category axis are set.
type categoryLabels struct {
	lines    [][]string // nil entries are skipped labels
	rotation float64
	// depth is how far the labels reach away from the axis.
	depth, width float64
}

// arrange sets the category labels in slots of the given size.
func (p *plotter) arrange(slot, room float64) categoryLabels {
	st := p.textOf(elCategoryAxis, p.xa.a.Text)
	line := p.lineHeight(st)
	n := len(p.cats)
	out := categoryLabels{lines: make([][]string, n)}
	if n == 0 {
		return out
	}
	// count labels stand at the places at(0), at(1), and so on.
	count, at := n, func(k int) int { return k }
	if p.labelled != nil {
		count, at = len(p.labelled), func(k int) int { return p.labelled[k] }
		if count == 0 {
			return out
		}
		slot = float64(slot*float64(n)) / float64(count)
	}
	// The widest of a spread sample stands for all of them.
	widest, word := 0.0, 0.0
	for k := 0; k < count; k += max(1, count/500) {
		i := at(k)
		widest = max(widest, p.width(p.cats[i], st))
		for w := range strings.FieldsSeq(p.cats[i]) {
			word = max(word, p.width(w, st))
		}
	}
	skip := p.xa.a.TickLabelSkip.Or(0)
	each := float64(slot * float64(max(skip, 1)))
	wrapAt := 0.0
	switch {
	case st.rotation.Set:
		out.rotation = st.rotation.Value
	case p.horizontal || widest <= each*0.95:
	case word <= each*0.95:
		wrapAt = each * 0.95
	case slot >= line*1.2:
		out.rotation = -45
	default:
		out.rotation = -90
	}
	// No axis has room for more than a couple of thousand labels.
	few := (count + 1999) / 2000
	if skip == 0 {
		switch {
		case p.horizontal || out.rotation == 0 && wrapAt == 0:
			need := widest
			if p.horizontal {
				need = line
			}
			skip = LabelSkip(count, slot, need)
		case out.rotation != 0:
			sin := math.Abs(math.Sin(out.rotation * math.Pi / 180))
			skip = LabelSkip(count, slot, line/max(sin, line/max(widest, line)))
		default:
			skip = 1
		}
	}
	skip = max(skip, few)
	// Turned and wrapped labels must leave the plot most of the room.
	limit := float64(room * 0.35)
	for k := 0; k < count; k += skip {
		i := at(k)
		s := p.cats[i]
		if wrapAt > 0 {
			out.lines[i] = p.wrap(s, st, wrapAt, 3)
		} else {
			out.lines[i] = []string{s}
		}
		w, h := p.block(out.lines[i], st)
		w = min(w, max(limit, widest))
		tw, th := turned(w, h, out.rotation)
		out.depth, out.width = max(out.depth, th), max(out.width, tw)
	}
	out.depth = min(out.depth, limit)
	if p.horizontal {
		out.depth = min(out.width, float64(room*0.4))
	}
	return out
}

func (p *plotter) widest(s *axisState) float64 {
	st := p.textOf(axisElement(s.a), s.a.Text)
	w := 0.0
	for _, t := range s.labels {
		w = max(w, p.width(t, st))
	}
	return w
}

// titleSize is the depth an axis title takes.
func (p *plotter) titleSize(a *Axis) float64 {
	if a.Title == nil || a.Hidden {
		return 0
	}
	return p.lineHeight(p.textOf(elAxisTitle, a.Title.Font)) + 4
}

// inner takes the room of the tick labels and axis titles out of the plot.
func (p *plotter) inner() {
	p.scaleAxes()
	p.sides()
	var left, right, top, bottom float64
	add := func(vertical bool, side int, size float64) {
		switch {
		case vertical && side < 0:
			left += size
		case vertical && side > 0:
			right += size
		case side < 0:
			bottom += size
		case side > 0:
			top += size
		}
	}
	for i, y := range p.ya {
		side := y.side
		if visible(y.a) {
			if p.horizontal {
				add(false, side, p.lineHeight(p.textOf(elValueAxis, y.a.Text))+tick+2)
			} else {
				add(true, side, p.widest(y)+tick+3)
			}
		}
		titleSide := side
		if titleSide == 0 {
			titleSide = -1 + 2*min(i, 1)
		}
		add(!p.horizontal, titleSide, p.titleSize(y.a))
	}
	x := p.xa
	titleSide := x.side
	if titleSide == 0 {
		titleSide = -1
	}
	add(p.horizontal, titleSide, p.titleSize(x.a))
	if x.values {
		if visible(x.a) {
			add(false, x.side, p.lineHeight(p.textOf(elValueAxis, x.a.Text))+tick+2)
			right = max(right, p.widest(x)/2)
		}
	} else if visible(x.a) && p.table == nil {
		length := p.r.Width - left - right
		room := p.r.Height
		if p.horizontal {
			length, room = p.r.Height-top-bottom, p.r.Width
		}
		cl := p.arrange(length/float64(max(p.n, 1)), room)
		if x.side != 0 {
			add(p.horizontal, x.side, cl.depth+tick+2)
		}
	}
	// Half a label of the value axis sticks out above the plot.
	if !p.horizontal && len(p.ya) > 0 && visible(p.ya[0].a) && top == 0 {
		top = p.lineHeight(p.base) / 2
	}
	if t := p.table; t != nil {
		left = max(left, t.nameWidth)
		bottom += t.height()
	}
	p.r = Rect{p.r.X + left, p.r.Y + top, max(1, p.r.Width-left-right), max(1, p.r.Height-top-bottom)}
}

// cartesian draws the charts that have a category or x axis and value axes.
func (l *layouter) cartesian(outer Rect, fixed bool) {
	if l.c.Groups[0].Type == Surface {
		l.surface(outer)
		return
	}
	p := l.newPlotter()
	p.r = outer
	p.table = p.newTable(outer)
	if fixed {
		p.scaleAxes()
		p.sides()
	} else {
		p.inner()
		// The plot is now smaller, which may change the units.
		p.scaleAxes()
		p.sides()
	}
	l.background(p.r)
	p.gridlines()
	for _, ly := range p.layers {
		switch ly.g.Type {
		case Area:
			p.areas(ly)
		}
	}
	p.bars()
	for _, ly := range p.layers {
		switch ly.g.Type {
		case Waterfall:
			p.drawWaterfall(ly)
		case Histogram, Pareto:
			p.drawHistogram(ly)
		case BoxWhisker:
			p.drawBoxes(ly)
		}
	}
	p.axisLines()
	for _, ly := range p.layers {
		switch ly.g.Type {
		case Line, Scatter:
			p.lineLayer(ly)
		case Stock:
			p.stock(ly)
		case Bubble:
			p.bubbles(ly)
		case Pareto:
			p.paretoLine(ly)
		}
	}
	for _, ly := range p.layers {
		p.errorBars(ly)
		p.trendlines(ly)
	}
	for _, ly := range p.layers {
		p.pointLabels(ly)
	}
	p.axisLabels()
}

// ---- gridlines, axis lines and labels ----

// major returns the fractions of the major ticks of an axis.
func (p *plotter) major(s *axisState) []float64 {
	var out []float64
	if s.values {
		for _, v := range s.scale.Ticks() {
			out = append(out, s.frac(v))
		}
		return out
	}
	if s == p.xa && p.date != nil {
		return p.dateTicks(p.date.major)
	}
	n := p.n
	if !p.between {
		n--
	}
	step := s.a.TickMarkSkip.Or(1)
	// Ticks closer than two points would run together.
	length := p.r.Width
	if p.horizontal {
		length = p.r.Height
	}
	step = max(step, int(float64(2*n)/max(length, 1))+1)
	for i := 0; i <= n; i += step {
		out = append(out, float64(i)/float64(max(n, 1)))
	}
	return out
}

// dateTicks are the fractions of the tick marks at places of a date axis: the
// edges before them when the dates stand between the marks, else their middles.
func (p *plotter) dateTicks(places []int) []float64 {
	n := p.n
	if !p.between {
		n--
	}
	length := p.r.Width
	if p.horizontal {
		length = p.r.Height
	}
	// Marks closer than two points would run together.
	step := int(float64(2*len(places))/max(length, 1)) + 1
	var out []float64
	for i := 0; i < len(places); i += step {
		out = append(out, float64(places[i])/float64(max(n, 1)))
	}
	if p.between && len(places) > 0 {
		out = append(out, 1)
	}
	if p.xa.a.Reverse {
		for i := range out {
			out[i] = 1 - out[i]
		}
	}
	return out
}

func (p *plotter) minor(s *axisState) []float64 {
	if s == p.xa && p.date != nil {
		return p.dateTicks(p.date.minor)
	}
	major := p.major(s)
	div := 2
	if s.values {
		div = 5
		if u := s.scale.MinorUnit; u > 0 && s.scale.LogBase == 0 {
			div = int(max(1, min(20, math.Round(s.scale.MajorUnit/u))))
		}
	}
	var out []float64
	for i := 1; i < len(major); i++ {
		for k := 1; k < div; k++ {
			out = append(out, major[i-1]+float64((major[i]-major[i-1])*float64(k))/float64(div))
		}
	}
	return out
}

// rule draws a line across the plot at a fraction of an axis.
func (p *plotter) rule(s *axisState, f float64, st *Stroke) {
	if s == p.xa {
		a := p.across(f)
		if p.horizontal {
			p.segment(p.r.X, a, p.r.right(), a, st)
		} else {
			p.segment(a, p.r.Y, a, p.r.bottom(), st)
		}
		return
	}
	v := p.along(f)
	if p.horizontal {
		p.segment(v, p.r.Y, v, p.r.bottom(), st)
	} else {
		p.segment(p.r.X, v, p.r.right(), v, st)
	}
}

func (p *plotter) gridlines() {
	grid, faint := p.el(elMajorGrid).line, p.el(elMinorGrid).line
	for _, s := range append([]*axisState{p.xa}, p.ya...) {
		if s.a.MinorGridlines {
			if st := p.stroke(s.a.MinorGridlineFormat, faint, 0.75); st != nil {
				for _, f := range p.minor(s) {
					p.rule(s, f, st)
				}
			}
		}
		if s.a.MajorGridlines {
			if st := p.stroke(s.a.GridlineFormat, grid, 0.75); st != nil {
				for _, f := range p.major(s) {
					p.rule(s, f, st)
				}
			}
		}
	}
}

// ends returns how far a tick mark reaches to each side of its axis, positive
// towards the labels.
func ends(mark string) (in, out float64, ok bool) {
	switch mark {
	case "in":
		return -tick, 0, true
	case "out":
		return 0, tick, true
	case "cross":
		return -tick, tick, true
	}
	return 0, 0, false
}

func (p *plotter) axisLines() {
	for _, s := range append([]*axisState{p.xa}, p.ya...) {
		if s.a.Hidden {
			continue
		}
		st := p.stroke(s.a.Format, p.el(axisElement(s.a)).line, 0.75)
		if st == nil {
			continue
		}
		f := p.lineFrac(s)
		away := 1.0 // towards higher page coordinates
		if s.side > 0 {
			away = -1
		}
		// The axis runs along the category direction for x, else along the
		// value direction.
		flat := (s == p.xa) != p.horizontal
		var at float64
		if s == p.xa {
			at = p.along(f)
		} else {
			at = p.across(f)
		}
		if flat {
			p.segment(p.r.X, at, p.r.right(), at, st)
		} else {
			p.segment(at, p.r.Y, at, p.r.bottom(), st)
			away = -away
		}
		for _, m := range []struct {
			mark  string
			marks func(*axisState) []float64
			scale float64
		}{{string(s.a.MajorTickMark), p.major, 1}, {string(s.a.MinorTickMark), p.minor, 0.5}} {
			in, out, ok := ends(m.mark)
			if !ok {
				continue
			}
			in, out = float64(in*away*m.scale), float64(out*away*m.scale)
			for _, t := range m.marks(s) {
				var pos float64
				if s == p.xa {
					pos = p.across(t)
				} else {
					pos = p.along(t)
				}
				if flat {
					p.segment(pos, at+in, pos, at+out, st)
				} else {
					p.segment(at+in, pos, at+out, pos, st)
				}
			}
		}
	}
}

// edge is the page coordinate that labels and titles of an axis start from,
// and the direction they grow in.
func (p *plotter) edge(vertical bool, side int, line float64) (at, dir float64) {
	switch {
	case vertical && side < 0:
		return p.r.X, -1
	case vertical && side > 0:
		return p.r.right(), 1
	case side < 0:
		return p.r.bottom(), 1
	case side > 0:
		return p.r.Y, -1
	case vertical:
		return line, -1
	}
	return line, 1
}

func (p *plotter) axisLabels() {
	depth := map[int]float64{} // room used on each side: by direction
	key := func(vertical bool, side int) int {
		if vertical {
			return side
		}
		return 3 * side
	}
	// Values.
	for _, s := range append(slices.Clone(p.ya), p.xa) {
		if !s.values || !visible(s.a) {
			continue
		}
		vertical := (s == p.xa) == p.horizontal
		st := p.textOf(axisElement(s.a), s.a.Text)
		rotation := st.rotation.Or(0)
		var line float64
		if s == p.xa {
			line = p.along(p.lineFrac(s))
		} else {
			line = p.across(p.lineFrac(s))
		}
		at, dir := p.edge(vertical, s.side, line)
		at += float64(dir * (tick + 2))
		h := p.lineHeight(st)
		ticks := s.scale.Ticks()
		for i, t := range s.labels {
			f := s.frac(ticks[i])
			var pos float64
			if s == p.xa {
				pos = p.across(f)
			} else {
				pos = p.along(f)
			}
			w, th := turned(p.width(t, st), h, rotation)
			if vertical {
				p.text(t, st, at+float64(dir*w/2), pos, rotation)
			} else {
				p.text(t, st, pos, at+float64(dir*th/2), rotation)
			}
		}
		used := h
		if vertical {
			used = p.widest(s)
		}
		depth[key(vertical, s.side)] += used + tick + 3
	}
	// Categories.
	if t := p.table; t != nil {
		// The table goes below the plot and what stands under it.
		side := key(false, -1)
		p.drawTable(depth[side])
		depth[side] += t.height()
	}
	if x := p.xa; !x.values && visible(x.a) && p.n > 0 && p.table == nil {
		st := p.textOf(elCategoryAxis, x.a.Text)
		length, room := p.r.Width, p.d.Height
		if p.horizontal {
			length, room = p.r.Height, p.d.Width
		}
		cl := p.arrange(length/float64(p.n), room)
		at, dir := p.edge(p.horizontal, x.side, p.along(p.lineFrac(x)))
		at += float64(dir * (tick + 2) * x.a.offset())
		for i, lines := range cl.lines {
			if lines == nil {
				continue
			}
			pos := p.across(p.center(i))
			w, h := p.block(lines, st)
			tw, th := turned(w, h, cl.rotation)
			switch {
			case p.horizontal:
				for k, s := range lines {
					p.text(s, st, at+float64(float64(dir*tw)/2), pos+float64(p.lineHeight(st)*(float64(k)-float64(float64(len(lines)-1)/2))), cl.rotation)
				}
			case cl.rotation == 0:
				top := at
				if dir < 0 {
					top = at - h
				}
				p.lines(lines, st, pos, top)
			case cl.rotation == -90 || cl.rotation == 90:
				p.text(lines[0], st, pos, at+float64(dir*th/2), cl.rotation)
			default:
				// A slanted label ends under its category.
				sign := 1.0
				if cl.rotation < 0 {
					sign = -1
				}
				p.text(lines[0], st, pos+float64(float64(float64(sign*tw)/2)*dir), at+float64(float64(dir*th)/2), cl.rotation)
			}
		}
		depth[key(p.horizontal, x.side)] += cl.depth + tick + 3
	}
	// Titles.
	for i, s := range append([]*axisState{p.xa}, p.ya...) {
		t := s.a.Title
		if t == nil || s.a.Hidden {
			continue
		}
		vertical := (s == p.xa) == p.horizontal
		side := s.side
		if side == 0 {
			side = -1 + 2*max(0, min(i-1, 1))
		}
		st := p.textOf(elAxisTitle, t.Font)
		text := t.Text
		if text == "" {
			text = "Axis Title"
		}
		at, dir := p.edge(vertical, side, 0)
		at += float64(dir * (depth[key(vertical, side)] + float64(p.lineHeight(st)/2) + 2))
		depth[key(vertical, side)] += p.lineHeight(st) + 4
		x, y, rotation := p.r.X+float64(p.r.Width/2), at, 0.0
		if vertical {
			x, y, rotation = at, p.r.Y+float64(p.r.Height/2), -90
		}
		rotation = st.rotation.Or(rotation)
		if t.Layout != nil {
			w := p.width(text, st)
			box := p.manual(t.Layout, Rect{x, y, 0, 0})
			bw, bh := turned(w, p.lineHeight(st), rotation)
			x, y = box.X+float64(bw/2), box.Y+float64(bh/2)
		}
		p.text(strings.ReplaceAll(text, "\n", " "), st, x, y, rotation)
	}
	// The unit a scale is shown in.
	for _, y := range p.ya {
		if y.a.DisplayUnit != "" && visible(y.a) {
			unit := y.a.DisplayUnit
			if _, ok := displayUnits[unit]; !ok {
				unit = "×" + unit
			} else {
				unit = strings.ToUpper(unit[:1]) + unit[1:]
			}
			st := p.textOf(elValueAxis, y.a.Text)
			st.rotation = drawing.Opt[float64]{}
			at, dir := p.edge(!p.horizontal, y.side, 0)
			at += float64(dir * (depth[key(!p.horizontal, y.side)] + float64(p.lineHeight(st)/2)))
			if p.horizontal {
				p.text(unit, st, p.r.right()-float64(p.width(unit, st)/2), at, 0)
			} else {
				p.text(unit, st, at, p.r.Y+float64(p.width(unit, st)/2), -90)
			}
		}
	}
}

// axisElement is the kind of default formatting an axis has.
func axisElement(a *Axis) element {
	switch a.Kind {
	case "value":
		return elValueAxis
	case "series":
		return elSeriesAxis
	}
	return elCategoryAxis
}

// lastDay is the serial number of the date at the last place of a date axis.
func (a *Axis) lastDay(d *dateScale) int {
	day, ok := d.after(d.start, d.n-1, d.base)
	if !ok {
		return d.start
	}
	return day
}

// offset is the label distance as a factor.
func (a *Axis) offset() float64 {
	if a.LabelOffset == 0 {
		return 1
	}
	return float64(a.LabelOffset) / 100
}
