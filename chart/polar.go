package chart

import (
	"math"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
)

// ---- pies ----

// slicePath is the part of a ring between two radii and two angles; an inner
// radius of zero makes a slice of a pie.
func slicePath(cx, cy, inner, outer, a, b float64) Path {
	var p Path
	full := b-a >= 2*math.Pi-1e-9
	switch {
	case full:
		p = circlePath(cx, cy, outer)
		if inner > 0 {
			p.arc(cx, cy, inner, 2*math.Pi, 0, true)
			p.close()
		}
		return p
	case inner > 0:
		p.arc(cx, cy, outer, a, b, true)
		p.arc(cx, cy, inner, b, a, false)
	default:
		p.move(cx, cy)
		p.arc(cx, cy, outer, a, b, false)
	}
	p.close()
	return p
}

func polar(cx, cy, r, a float64) (float64, float64) {
	return cx + float64(r*math.Sin(a)), cy - float64(r*math.Cos(a))
}

// wedge is one slice still to be drawn.
type wedge struct {
	point   int // index in the series
	value   float64
	share   float64
	a, b    float64
	fill    *Paint
	stroke  *Stroke
	explode float64 // fraction of the radius
	name    string
}

func (l *layouter) wedges(g *Group, s *Series, names []string) []wedge {
	points := overrides(s)
	var out []wedge
	total := 0.0
	for i := range s.Values.Len() {
		v := math.Abs(s.value(i))
		if math.IsNaN(v) {
			v = 0
		}
		total += v
		w := wedge{point: i, value: v, explode: float64(s.Explosion) / 100}
		if o := points[i]; o != nil && o.Explosion.Set {
			w.explode = float64(o.Explosion.Value) / 100
		}
		w.fill, w.stroke = l.styleOf(g, s, points[i], i)
		if i < len(names) {
			w.name = names[i]
		}
		out = append(out, w)
	}
	for i := range out {
		if total > 0 {
			out[i].share = out[i].value / total
		}
	}
	return out
}

// turn gives the wedges their angles, clockwise from start.
func turn(w []wedge, start float64) {
	for i := range w {
		w[i].a = start
		start += float64(w[i].share * 2 * math.Pi)
		w[i].b = start
	}
}

// circle draws wedges as a ring and their labels.
func (l *layouter) circle(g *Group, s *Series, w []wedge, cx, cy, inner, radius float64) {
	for _, x := range w {
		if x.share <= 0 {
			continue
		}
		mid := (x.a + x.b) / 2
		ox, oy := polar(cx, cy, float64(radius*x.explode), mid)
		l.draw(slicePath(ox, oy, inner, radius, x.a, x.b), x.fill, x.stroke)
	}
	labels := newSeriesLabels(g, s)
	for _, x := range w {
		lb, rich := labels.at(x.point)
		if lb == nil || x.share <= 0 {
			continue
		}
		value := x.value
		if x.point >= 0 {
			value = s.value(x.point)
		}
		lines := l.labelText(lb, s, x.name, value, x.share)
		if rich != "" {
			lines = strings.Split(rich, "\n")
		}
		mid := (x.a + x.b) / 2
		st := l.textOf(elDataLabel, lb.Text)
		at := 0.65
		switch {
		case inner > 0:
			at = (inner/radius + 1) / 2
		case lb.Position == "ctr":
			at = 0.5
		case lb.Position == "inEnd":
			at = 0.8
		case lb.Position == "outEnd":
			at = 1
		}
		px, py := polar(cx, cy, float64(radius*(at+x.explode)), mid)
		var dx, dy float64
		if lb.Position == "outEnd" && inner == 0 {
			dx, dy = math.Sin(mid), -math.Cos(mid)
		}
		l.label(lines, st, lb, px, py, dx, dy)
	}
}

func (l *layouter) pie(r Rect) {
	g := l.c.Groups[0]
	l.background(r)
	series := orderedSeries(g)
	if len(series) == 0 {
		return
	}
	if g.Type != Doughnut {
		series = series[:1]
	}
	series = series[:min(len(series), 64)]
	names := categoryNames(series)
	start := float64(g.FirstSliceAngle) * math.Pi / 180
	// Room for labels outside the pie and for slices pulled out of it.
	var marginX, marginY, explode float64
	for _, s := range series {
		explode = max(explode, float64(s.Explosion)/100)
		for _, p := range s.Points {
			explode = max(explode, float64(p.Explosion.Or(0))/100)
		}
		labels := newSeriesLabels(g, s)
		if labels.all != nil && labels.all.Position == "outEnd" {
			w := 0.0
			for _, n := range names[:min(len(names), 500)] {
				st := l.textOf(elDataLabel, labels.all.Text)
				lines := l.labelText(labels.all, s, n, 100, 0.5)
				bw, _ := l.block(lines, st)
				w = max(w, bw)
			}
			marginX, marginY = w+4, l.lineHeight(l.base)+4
		}
	}
	radius := max(1, min(float64(r.Width/2)-marginX, float64(r.Height/2)-marginY)) / (1 + explode)
	cx, cy := r.X+float64(r.Width/2), r.Y+float64(r.Height/2)
	switch {
	case g.Type == OfPie:
		l.ofPie(g, series[0], names, r)
	case g.Type == Doughnut:
		inner := float64(radius*float64(g.HoleSize)) / 100
		ring := (radius - inner) / float64(len(series))
		for i, s := range series {
			w := l.wedges(g, s, names)
			turn(w, start)
			in := inner + float64(float64(i)*ring)
			l.circle(g, s, w, cx, cy, in, in+ring)
		}
	default:
		w := l.wedges(g, series[0], names)
		turn(w, start)
		l.circle(g, series[0], w, cx, cy, 0, radius)
	}
}

// secondary reports which points of a pie of pie go to the second plot.
func secondary(g *Group, w []wedge) []bool {
	out := make([]bool, len(w))
	last := func(n int) {
		for i := max(0, len(w)-n); i < len(w); i++ {
			out[i] = true
		}
	}
	switch g.SplitType {
	case "pos":
		last(int(max(0, min(g.SplitPos, 1e9))))
	case "val":
		for i := range w {
			out[i] = w[i].value < g.SplitPos
		}
	case "percent":
		for i := range w {
			out[i] = w[i].share < g.SplitPos/100
		}
	case "cust":
		for _, i := range g.CustomSplit {
			if i < len(out) {
				out[i] = true
			}
		}
	default:
		last((len(w) + 2) / 3)
	}
	return out
}

// ofPie draws the main pie, with one slice standing for the points that the
// second plot shows.
func (l *layouter) ofPie(g *Group, s *Series, names []string, r Rect) {
	all := l.wedges(g, s, names)
	var main, side []wedge
	rest, share := 0.0, 0.0
	for i, second := range secondary(g, all) {
		if second {
			side = append(side, all[i])
			rest += all[i].value
			share += all[i].share
		} else {
			main = append(main, all[i])
		}
	}
	size := float64(g.SecondSize) / 100
	radius := max(1, min(r.Height/2, r.Width/(2.6+float64(2*size))))
	cx, cy := r.X+radius, r.Y+float64(r.Height/2)
	if len(side) == 0 {
		turn(all, 0)
		l.circle(g, s, all, cx, cy, 0, radius)
		return
	}
	other := l.color(len(all), len(all)+1)
	main = append(main, wedge{point: -1, value: rest, share: share, fill: &Paint{Color: other}, stroke: &Stroke{Color: l.c.scheme("bg1", 0, 0), Width: 0.75}, name: "Other"})
	// The slice for the rest faces the second plot.
	turn(main, math.Pi/2+float64(share*math.Pi))
	l.circle(g, s, main, cx, cy, 0, radius)
	for i := range side {
		side[i].share = 0
		if rest > 0 {
			side[i].share = side[i].value / rest
		}
		side[i].explode = 0
	}
	r2 := float64(radius * size)
	o := main[len(main)-1]
	ax, ay := polar(cx, cy, radius, o.a)
	bx, by := polar(cx, cy, radius, o.b)
	line := l.el(elSeriesLine).line
	x := r.right() - float64(2*r2)
	if g.BarOfPie {
		x = r.right() - float64(r2*1.5)
		l.segment(ax, ay, x, cy-r2, line)
		l.segment(bx, by, x, cy+r2, line)
		y := cy - r2
		for _, w := range side {
			h := float64(w.share * 2 * r2)
			l.rect(x, y, r2, h, w.fill, w.stroke)
			if lb, _ := newSeriesLabels(g, s).at(w.point); lb != nil {
				l.label(l.labelText(lb, s, w.name, w.value, all[w.point].share), l.textOf(elDataLabel, lb.Text), lb, x+float64(r2/2), y+float64(h/2), 0, 0)
			}
			y += h
		}
		return
	}
	l.segment(ax, ay, x+r2, cy-r2, line)
	l.segment(bx, by, x+r2, cy+r2, line)
	turn(side, 0)
	l.circle(g, s, side, x+r2, cy, 0, r2)
}

// ---- radar ----

func (l *layouter) radar(r Rect) {
	p := l.newPlotter()
	p.r = r
	if len(p.ya) == 0 || p.n == 0 {
		l.background(r)
		return
	}
	y := p.ya[0]
	if y.lo > y.hi {
		y.lo, y.hi = 0, 1
	}
	st := l.textOf(elCategoryAxis, p.xa.a.Text)
	line := l.lineHeight(st)
	widest := 0.0
	for _, s := range p.cats[:min(len(p.cats), 500)] {
		widest = max(widest, l.width(s, st))
	}
	radius := max(1, min(float64(r.Width/2)-min(widest, float64(r.Width/4))-6, float64(r.Height/2)-line-4))
	cx, cy := r.X+float64(r.Width/2), r.Y+float64(r.Height/2)
	y.scale = scaleAxis(y.a, y.lo, y.hi, y.percent, intervals(radius, float64(l.lineHeight(l.base)*2)))
	p.tickLabels(y)
	l.background(Rect{cx - radius, cy - radius, 2 * radius, 2 * radius})
	angle := func(i int) float64 { return float64(i) / float64(p.n) * 2 * math.Pi }
	polygon := func(radius float64) Path {
		var path Path
		step := 1 + p.n/720
		for i := 0; i < p.n; i += step {
			x, yy := polar(cx, cy, radius, angle(i))
			if i == 0 {
				path.move(x, yy)
			} else {
				path.line(x, yy)
			}
		}
		path.close()
		return path
	}
	grid := l.el(elMajorGrid).line
	ticks := y.scale.Ticks()
	if y.a.MajorGridlines {
		if s := l.stroke(y.a.GridlineFormat, grid, 0.75); s != nil {
			for _, v := range ticks {
				l.draw(polygon(float64(radius*y.frac(v))), nil, s)
			}
		}
	}
	if s := l.stroke(p.xa.a.Format, grid, 0.75); s != nil && !p.xa.a.Deleted {
		for i := 0; i < p.n; i += 1 + p.n/360 {
			x, yy := polar(cx, cy, radius, angle(i))
			l.segment(cx, cy, x, yy, s)
		}
	}
	for _, ly := range p.layers {
		for _, ps := range ly.series {
			var pts []Pos
			var at []int // the category of each point
			for i, v := range ps.top {
				if math.IsNaN(v) {
					continue
				}
				x, yy := polar(cx, cy, float64(radius*y.frac(v)), angle(i))
				pts, at = append(pts, Pos{x, yy}), append(at, i)
			}
			if len(pts) == 0 {
				continue
			}
			path := through(pts, false)
			if len(pts) == p.n || l.c.Blanks == BlanksSpan {
				path.close()
			}
			if ly.g.Style == "filled" {
				fill, stroke := l.seriesStyle(ly.g, ps.s)
				l.draw(path, fill, stroke)
				continue
			}
			l.draw(path, nil, l.lineStroke(ly.g, ps.s))
			points, plain := overrides(ps.s), l.marker(ly.g, ps.s, nil)
			for k, q := range pts {
				m := plain
				if o := points[ps.index(at[k])]; o != nil && (o.Marker != nil || o.Format != nil) {
					m = l.marker(ly.g, ps.s, o)
				}
				if m != nil {
					l.drawMarker(m, q.X, q.Y)
				}
			}
		}
	}
	if visible(y.a) {
		vs := l.textOf(elValueAxis, y.a.Text)
		for i, t := range y.labels {
			l.text(t, vs, cx-float64(l.width(t, vs)/2)-4, cy-float64(radius*y.frac(ticks[i])), 0)
		}
	}
	if visible(p.xa.a) {
		for i := 0; i < p.n; i += LabelSkip(p.n, 2*math.Pi*radius/float64(p.n), line) {
			a := angle(i)
			x, yy := polar(cx, cy, radius+5, a)
			w := l.width(p.cats[i], st)
			l.text(p.cats[i], st, x+float64(math.Sin(a)*w/2), yy-float64(math.Cos(a)*line/2), 0)
		}
	}
}

// ---- treemap and sunburst ----

// node is a branch of the hierarchy of an extended chart.
type node struct {
	name     string
	value    float64
	point    int // the point of a leaf, else -1
	children []*node
}

// hierarchy builds the tree of the points from their category levels, the
// outermost level first.
func hierarchy(s *Series) *node {
	root := &node{point: -1}
	d := s.Categories
	type key struct {
		parent *node
		name   string
	}
	seen := map[key]*node{}
	for i := range s.Values.Len() {
		v := s.value(i)
		if !(v > 0) {
			continue
		}
		at := root
		root.value += v
		if d != nil {
			for k := len(d.Levels) - 1; k >= 0; k-- {
				name := ""
				if i < len(d.Levels[k]) {
					name = d.Levels[k][i]
				}
				if name == "" {
					continue
				}
				next := seen[key{at, name}]
				if next == nil {
					next = &node{name: name, point: -1}
					seen[key{at, name}] = next
					at.children = append(at.children, next)
				}
				next.value += v
				at = next
			}
		}
		leaf := &node{value: v, point: i}
		if d != nil && i < len(d.Strings) {
			leaf.name = d.Strings[i]
		}
		at.children = append(at.children, leaf)
	}
	return root
}

// squarify divides r among the nodes, largest first, keeping the rectangles
// close to squares.
func squarify(nodes []*node, total float64, r Rect, place func(*node, Rect)) {
	nodes = slices.Clone(nodes)
	slices.SortStableFunc(nodes, func(a, b *node) int {
		switch {
		case a.value > b.value:
			return -1
		case a.value < b.value:
			return 1
		}
		return 0
	})
	if !(total > 0) {
		return
	}
	scale := r.Width * r.Height / total
	for len(nodes) > 0 && r.Width > 0.01 && r.Height > 0.01 {
		side := min(r.Width, r.Height)
		sum, worst := 0.0, math.Inf(1)
		n := 0
		for n < len(nodes) {
			area := float64(nodes[n].value * scale)
			s := sum + area
			// The largest and the smallest of the row decide its worst shape.
			largest := float64(nodes[0].value * scale)
			w := max(float64(side*side*largest)/float64(s*s), float64(s*s)/float64(side*side*area))
			if n > 0 && w > worst {
				break
			}
			sum, worst = s, w
			n++
		}
		depth := sum / side
		at := 0.0
		for _, c := range nodes[:n] {
			length := float64(c.value*scale) / depth
			if r.Width >= r.Height {
				place(c, Rect{r.X, r.Y + at, depth, length})
			} else {
				place(c, Rect{r.X + at, r.Y, length, depth})
			}
			at += length
		}
		if r.Width >= r.Height {
			r.X, r.Width = r.X+depth, r.Width-depth
		} else {
			r.Y, r.Height = r.Y+depth, r.Height-depth
		}
		nodes = nodes[n:]
	}
}

func (l *layouter) pointFill(s *Series, points map[int]*DataPoint, point, branch int) *Paint {
	def := l.point(elDataPoint, branch, max(branch+1, 6))
	var fill drawing.Fill
	if s.Format != nil {
		fill = s.Format.Fill
	}
	if p := points[point]; p != nil && p.Format != nil && p.Format.Fill.Kind != drawing.FillUnset {
		fill = p.Format.Fill
	}
	return l.paint(fill, def.fill)
}

// inside writes a label in the middle of a box when it fits.
func (l *layouter) inside(name string, box Rect, st textStyle) {
	if name != "" && l.width(name, st) <= box.Width-2 && l.lineHeight(st) <= box.Height {
		l.text(name, st, box.X+float64(box.Width/2), box.Y+float64(box.Height/2), 0)
	}
}

func (l *layouter) treemap(r Rect) {
	l.background(r)
	g := l.c.Groups[0]
	if len(g.Series) == 0 {
		return
	}
	s := g.Series[0]
	root := hierarchy(s)
	points := overrides(s)
	border := &Stroke{Color: l.c.scheme("bg1", 0, 0), Width: 1}
	white := l.base
	white.color = l.c.scheme("bg1", 0, 0)
	head := white
	head.bold = true
	var walk func(n *node, box Rect, branch, depth int)
	walk = func(n *node, box Rect, branch, depth int) {
		if len(n.children) == 0 {
			l.rect(box.X, box.Y, box.Width, box.Height, l.pointFill(s, points, n.point, branch), border)
			l.inside(n.name, box, white)
			return
		}
		banner := 0.0
		if depth == 1 && box.Height > 3*l.lineHeight(head) {
			banner = l.lineHeight(head) + 2
			l.rect(box.X, box.Y, box.Width, banner, &Paint{Color: l.color(branch, max(branch+1, 6))}, border)
			l.inside(n.name, Rect{box.X, box.Y, box.Width, banner}, head)
		}
		squarify(n.children, n.value, Rect{box.X, box.Y + banner, box.Width, box.Height - banner}, func(c *node, b Rect) { walk(c, b, branch, depth+1) })
	}
	i := 0
	index := map[*node]int{}
	for _, c := range root.children {
		index[c] = i
		i++
	}
	squarify(root.children, root.value, r, func(c *node, b Rect) { walk(c, b, index[c], 1) })
}

func (l *layouter) sunburst(r Rect) {
	l.background(r)
	g := l.c.Groups[0]
	if len(g.Series) == 0 {
		return
	}
	s := g.Series[0]
	root := hierarchy(s)
	points := overrides(s)
	var depth func(*node) int
	depth = func(n *node) int {
		d := 0
		for _, c := range n.children {
			d = max(d, depth(c)+1)
		}
		return d
	}
	rings := depth(root)
	if rings == 0 {
		return
	}
	radius := max(1, min(r.Width, r.Height)/2)
	cx, cy := r.X+float64(r.Width/2), r.Y+float64(r.Height/2)
	ring := radius * 0.8 / float64(rings)
	hole := radius * 0.2
	border := &Stroke{Color: l.c.scheme("bg1", 0, 0), Width: 1}
	white := l.base
	white.color = l.c.scheme("bg1", 0, 0)
	var walk func(n *node, a, b float64, branch, level int)
	walk = func(n *node, a, b float64, branch, level int) {
		at := a
		for i, c := range n.children {
			if level == 0 {
				branch = i
			}
			to := at + float64((b-a)*c.value/n.value)
			inner := hole + float64(float64(level)*ring)
			l.draw(slicePath(cx, cy, inner, inner+ring, at, to), l.pointFill(s, points, c.point, branch), border)
			mid, rr := float64((at+to)/2), inner+float64(ring/2)
			x, y := polar(cx, cy, rr, mid)
			room := min(ring, rr*(to-at))
			if c.name != "" && l.width(c.name, white) <= max(room, ring-2) && l.lineHeight(white) <= float64(rr*(to-at))+2 {
				// Labels run along the radius, turned to read upright.
				deg := math.Mod(mid*180/math.Pi, 360) - 90
				if deg > 90 {
					deg -= 180
				}
				l.text(c.name, white, x, y, deg)
			}
			walk(c, at, to, branch, level+1)
			at = to
		}
	}
	walk(root, 0, 2*math.Pi, 0, 0)
}

// ---- funnel ----

func (l *layouter) funnel(r Rect, fixed bool) {
	g := l.c.Groups[0]
	if len(g.Series) == 0 {
		l.background(r)
		return
	}
	s := g.Series[0]
	cats := categoryNames(g.Series[:1])
	var axis *Axis
	for _, a := range l.c.Axes {
		if a.Kind == "category" {
			axis = a
		}
	}
	labelled := axis == nil || visible(axis)
	st := l.base
	if axis != nil {
		st = l.c.with(st, axis.Text)
	}
	widest := 0.0
	for _, c := range cats[:min(len(cats), 500)] {
		widest = max(widest, l.width(c, st))
	}
	if labelled && !fixed && s.Categories != nil {
		used := min(widest+8, r.Width/3)
		r.X, r.Width = r.X+used, r.Width-used
	}
	l.background(r)
	if len(cats) == 0 {
		return
	}
	largest := 0.0
	for i := range s.Values.Len() {
		largest = max(largest, math.Abs(s.value(i)))
	}
	slot := r.Height / float64(len(cats))
	// The gap width is in percent of a bar's height.
	height := slot / (1 + float64(g.GapWidth)/100)
	labels := newSeriesLabels(g, s)
	points := overrides(s)
	for i := range cats {
		top := r.Y + float64(float64(i)*slot) + float64((slot-height)/2)
		v := math.Abs(s.value(i))
		if largest > 0 && v > 0 {
			w := r.Width * v / largest
			l.rect(r.X+float64((r.Width-w)/2), top, w, height, l.pointFill(s, points, i, s.Index), l.stroke(s.Format, nil, 0.75))
		}
		if lb, _ := labels.at(i); lb != nil && !math.IsNaN(v) {
			l.label(l.labelText(lb, s, cats[i], s.value(i), math.NaN()), l.textOf(elDataLabel, lb.Text), lb, r.X+float64(r.Width/2), top+float64(height/2), 0, 0)
		}
		if labelled && s.Categories != nil && i%LabelSkip(len(cats), slot, l.lineHeight(st)) == 0 {
			l.text(cats[i], st, r.X-4-float64(l.width(cats[i], st)/2), top+float64(height/2), 0)
		}
	}
}
