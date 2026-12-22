package smartart

import (
	"math"
	"slices"
	"strconv"

	"recursiveai.org/go/onedocument/drawing"
)

func (it *item) param(name, or string) string {
	if v, ok := it.params[name]; ok {
		return v
	}
	return or
}

func (it *item) connector() bool { return it.alg == "conn" }

// spacer reports a node that only takes up room.
func (it *item) spacer() bool { return it.alg == "sp" || it.alg == "conn" }

func hierarchical(alg string) bool { return alg == "hierRoot" || alg == "hierChild" }

// place gives a node its box and arranges what is under it.
func (x *expander) place(it *item, box rect) error {
	if err := x.spend(1); err != nil {
		return err
	}
	var sx, sy float64 = 1, 1
	if w, ok := it.prop("w"); ok && w > 0 {
		sx = box.w / w
	}
	if h, ok := it.prop("h"); ok && h > 0 {
		sy = box.h / h
	}
	if err := x.rescale(it, sx, sy); err != nil {
		return err
	}
	if it.alg == "composite" {
		// The aspect ratio of width to height, the largest that fits.
		if ar := number(it.param("ar", ""), 0); ar > 0 && box.w > 0 && box.h > 0 {
			if w := float64(box.h * ar); w < box.w {
				box.x, box.w = box.x+float64((box.w-w)/2), w
			} else {
				h := box.w / ar
				box.y, box.h = box.y+float64((box.h-h)/2), h
			}
		}
	}
	if hierarchical(it.alg) {
		return x.hierarchy(it, box)
	}
	it.box, it.placed = box, true
	if it.connector() {
		return nil // placed once everything it joins is
	}
	if err := x.apply(it); err != nil {
		return err
	}
	if len(it.kids) == 0 {
		return nil
	}
	if it.alg != "composite" {
		for _, k := range it.kids {
			if err := x.presize(k); err != nil {
				return err
			}
		}
	}
	switch it.alg {
	case "lin":
		return x.linear(it)
	case "snake":
		return x.snake(it)
	case "cycle":
		return x.cycle(it)
	case "pyra":
		return x.pyramid(it)
	case "tx", "sp":
		for _, k := range it.kids {
			if err := x.place(k, box); err != nil {
				return err
			}
		}
		return nil
	}
	return x.composite(it)
}

// composite places every child by its own constraints (21.4.7.1).
func (x *expander) composite(it *item) error {
	boxes := make([]rect, len(it.kids))
	var x0, y0, x1, y1 float64
	for i, k := range it.kids {
		l, w := k.edges("l", "r", "ctrX", "w", it.box.w)
		t, h := k.edges("t", "b", "ctrY", "h", it.box.h)
		off := func(name string) float64 { v, _ := k.prop(name); return v }
		l += off("lOff") + off("ctrXOff")
		t += off("tOff") + off("ctrYOff")
		w += off("wOff")
		h += off("hOff")
		boxes[i] = rect{l, t, max(0, w), max(0, h)}
		if !k.spacer() {
			x0, y0, x1, y1 = min(x0, l), min(y0, t), max(x1, l+boxes[i].w), max(y1, t+boxes[i].h)
		}
	}
	// Children that stick out of the composite are centred in it together.
	var dx, dy float64
	if x0 < -0.5 || x1 > it.box.w+0.5 {
		dx = float64((it.box.w - x0 - x1) / 2)
	}
	if y0 < -0.5 || y1 > it.box.h+0.5 {
		dy = float64((it.box.h - y0 - y1) / 2)
	}
	// A constraint may measure a descendant, whose size is known only once it
	// is arranged: the later children see it.
	measured := slices.ContainsFunc(it.constraints, func(c *constraint) bool {
		return c.refTyp != "" && c.ref.for_ == "des"
	})
	for i, k := range it.kids {
		if measured && i > 0 {
			if err := x.apply(it); err != nil {
				return err
			}
		}
		b := boxes[i]
		b.x, b.y = it.box.x+b.x+dx, it.box.y+b.y+dy
		if err := x.place(k, b); err != nil {
			return err
		}
	}
	return nil
}

// linear places the children in a row or column, shrinking them together when
// they do not fit.
func (x *expander) linear(it *item) error {
	dir := it.param("linDir", "fromL")
	down := dir == "fromT" || dir == "fromB"
	main, cross := it.box.w, it.box.h
	mainName, crossName, mainTie := "w", "h", uint8(tiedW)
	if down {
		main, cross, mainName, crossName, mainTie = cross, main, "h", "w", tiedH
	}
	sp, _ := it.prop("sp")
	sizes := make([]float64, len(it.kids))
	crosses := make([]float64, len(it.kids))
	// A space that is a share of the whole keeps its size, and a negative one
	// moves back; the nodes and what is measured by them shrink.
	scaled := make([]bool, len(it.kids))
	total, kept := 0.0, 0.0
	for i, k := range it.kids {
		if v, ok := k.prop(mainName); ok {
			sizes[i] = v
			if !k.spacer() {
				sizes[i] = max(0, v)
			}
		} else if !k.spacer() {
			sizes[i] = main
		}
		if v, ok := k.prop(crossName); ok {
			crosses[i] = max(0, v)
		} else if !k.spacer() {
			crosses[i] = cross
		}
		scaled[i] = !k.spacer() || k.props[mainName].tied != 0
		if scaled[i] {
			total += sizes[i]
		} else {
			kept += sizes[i]
		}
		if i > 0 {
			total += sp
		}
	}
	s := 1.0
	if total+kept > main && total+kept > 0 {
		s = 0
		if total > 0 {
			s = max(0, main-kept) / total
		}
		if s == 0 {
			// The spaces alone do not fit: everything shrinks alike.
			s = main / (total + kept)
			for i := range scaled {
				scaled[i] = true
			}
		}
	}
	widest := 0.0
	for i, k := range it.kids {
		if scaled[i] && k.props[crossName].tied == mainTie {
			crosses[i] = float64(crosses[i] * s)
		}
		if !k.connector() {
			widest = max(widest, crosses[i])
		}
	}
	if widest > cross && widest > 0 {
		shrink := cross / widest
		s = float64(s * shrink)
		for i := range crosses {
			crosses[i] = float64(crosses[i] * shrink)
		}
		widest = cross
	}

	align := func(name string, free float64) float64 {
		switch it.param(name, "") {
		case "l", "t":
			return 0
		case "r", "b":
			return free
		}
		return float64(free / 2)
	}
	used := float64(total*s) + kept
	for i := range sizes {
		if scaled[i] {
			sizes[i] = float64(sizes[i] * s)
		}
	}
	groupAlign, crossAlign, nodeAlign := "horzAlign", "vertAlign", "nodeVertAlign"
	if down {
		groupAlign, crossAlign, nodeAlign = "vertAlign", "horzAlign", "nodeHorzAlign"
	}
	at := align(groupAlign, main-used)
	groupAt := align(crossAlign, cross-widest)
	for i, k := range it.kids {
		if i > 0 {
			at += float64(sp * s)
		}
		size, across := sizes[i], crosses[i]
		if k.connector() {
			across = widest
		}
		pos := at
		if dir == "fromR" || dir == "fromB" {
			pos = main - at - size
		}
		off := groupAt + align(nodeAlign, widest-across)
		box := rect{it.box.x + pos, it.box.y + off, max(0, size), across}
		if down {
			box = rect{it.box.x + off, it.box.y + pos, across, max(0, size)}
		}
		at += size
		if err := x.place(k, box); err != nil {
			return err
		}
	}
	return nil
}

// split separates the nodes an algorithm arranges from the spaces and
// connectors between them.
func split(kids []*item) (nodes, between []*item) {
	for _, k := range kids {
		if k.spacer() {
			between = append(between, k)
		} else {
			nodes = append(nodes, k)
		}
	}
	return nodes, between
}

// sizeOf is the largest size the nodes ask for.
func (it *item) sizeOf(nodes []*item) (w, h float64) {
	for _, k := range nodes {
		kw, ok := k.prop("w")
		if !ok {
			if kw, ok = k.prop("diam"); !ok {
				kw = it.box.w
			}
		}
		kh, ok := k.prop("h")
		if !ok {
			if kh, ok = k.prop("diam"); !ok {
				kh = it.box.h
			}
		}
		w, h = max(w, kw), max(h, kh)
	}
	return w, h
}

// snake fills rows, or columns, choosing the length that keeps the nodes
// largest unless the definition fixes it (21.4.7.49: bkpt, flowDir, grDir,
// contDir).
func (x *expander) snake(it *item) error {
	nodes, between := split(it.kids)
	n := len(nodes)
	if n == 0 {
		return x.composite(it)
	}
	columns := it.param("flowDir", "row") == "col"
	w, h := it.sizeOf(nodes)
	W, H := it.box.w, it.box.h
	if columns {
		w, h, W, H = h, w, H, W
	}
	gapName := "w"
	if columns {
		gapName = "h"
	}
	gap := 0.0
	for _, k := range between {
		if v, ok := k.prop(gapName); ok {
			gap = max(0, v)
			break
		}
	}
	lineGap, ok := it.prop("sp")
	if !ok {
		lineGap = gap
	}
	fit := func(k int) float64 {
		lines := (n + k - 1) / k
		tw := float64(float64(k)*w) + float64(float64(k-1)*gap)
		th := float64(float64(lines)*h) + float64(float64(lines-1)*lineGap)
		s := 1.0
		if tw > W && tw > 0 {
			s = W / tw
		}
		if th > H && th > 0 {
			s = min(s, H/th)
		}
		return s
	}
	per := 0
	if it.param("bkpt", "") == "fixed" {
		per = min(n, integer(it.param("bkPtFixedVal", ""), 2))
	}
	if per < 1 {
		if err := x.spend(n); err != nil {
			return err
		}
		best := 0.0
		for k := 1; k <= n; k++ {
			if s := fit(k); s > best+1e-9 || s >= best-1e-9 {
				best, per = s, k
			}
		}
	}
	s := fit(per)
	lines := (n + per - 1) / per
	w, h, gap, lineGap = float64(w*s), float64(h*s), float64(gap*s), float64(lineGap*s)
	full := float64(float64(per)*w) + float64(float64(per-1)*gap)
	tall := float64(float64(lines)*h) + float64(float64(lines-1)*lineGap)
	x0, y0 := float64((W-full)/2), float64((H-tall)/2)
	grow := it.param("grDir", "tL")
	mirrorX, mirrorY := grow == "tR" || grow == "bR", grow == "bL" || grow == "bR"
	if columns {
		mirrorX, mirrorY = mirrorY, mirrorX
	}
	for i, k := range nodes {
		line, pos := i/per, i%per
		count := min(per, n-line*per)
		start := x0
		if it.param("off", "") == "ctr" {
			start = float64((W - float64(float64(count)*w) - float64(float64(count-1)*gap)) / 2)
		}
		if it.param("contDir", "sameDir") == "revDir" && line%2 == 1 {
			pos = per - 1 - pos
		}
		u := start + float64(float64(pos)*(w+gap))
		v := y0 + float64(float64(line)*(h+lineGap))
		if mirrorX {
			u = W - u - w
		}
		if mirrorY {
			v = H - v - h
		}
		box := rect{it.box.x + u, it.box.y + v, w, h}
		if columns {
			box = rect{it.box.x + v, it.box.y + u, h, w}
		}
		if err := x.place(k, box); err != nil {
			return err
		}
	}
	// What is between two nodes is centred between them.
	previous := 0
	for _, k := range it.kids {
		if !k.spacer() {
			previous++
			continue
		}
		a := nodes[max(0, min(previous-1, n-1))].box
		b := nodes[max(0, min(previous, n-1))].box
		side := max(0, gap)
		if side == 0 {
			side = float64(0.2 * min(w, h))
		}
		kw, ok := k.prop("w")
		if !ok || kw <= 0 {
			kw = side
		}
		kh, ok := k.prop("h")
		if !ok || kh <= 0 {
			kh = side
		}
		kw, kh = min(kw, w, h), min(kh, w, h)
		cx, cy := float64((a.cx()+b.cx())/2), float64((a.cy()+b.cy())/2)
		if err := x.place(k, rect{cx - float64(kw/2), cy - float64(kh/2), kw, kh}); err != nil {
			return err
		}
	}
	return nil
}

func radians(degrees float64) float64 { return float64(degrees*math.Pi) / 180 }

// cycle places the nodes at equal angles on a circle or an arc, clockwise from
// the top (21.4.7.49: stAng, spanAng, ctrShpMap, rotPath).
func (x *expander) cycle(it *item) error {
	nodes, between := split(it.kids)
	var centre *item
	if it.param("ctrShpMap", "none") == "fNode" && len(nodes) > 0 {
		centre, nodes = nodes[0], nodes[1:]
	}
	n := len(nodes)
	all := nodes
	if centre != nil {
		all = append([]*item{centre}, nodes...)
	}
	if len(all) == 0 {
		return x.composite(it)
	}
	start := number(it.param("stAng", ""), 0)
	span := max(-360, min(number(it.param("spanAng", ""), 360), 360))
	step := 0.0
	if math.Abs(span) >= 360 {
		step = span / float64(max(1, n))
	} else if n > 1 {
		step = span / float64(n-1)
	}
	w, h := it.sizeOf(all)
	sib, ok := it.prop("sibSp")
	if !ok {
		sib = float64(0.3 * min(w, h))
	}
	// The least radius that keeps neighbours, and the centre, apart.
	need := math.Sqrt(float64(w*w)+float64(h*h)) + sib
	radius := 0.0
	if chord := math.Abs(math.Sin(radians(step) / 2)); n > 1 && chord > 1e-6 {
		radius = need / float64(2*chord)
	}
	if centre != nil {
		radius = max(radius, need)
	}
	s := 1.0
	if tw := float64(2*radius) + w; tw > it.box.w && tw > 0 {
		s = it.box.w / tw
	}
	if th := float64(2*radius) + h; th > it.box.h && th > 0 {
		s = min(s, it.box.h/th)
	}
	w, h, radius = float64(w*s), float64(h*s), float64(radius*s)
	cx, cy := it.box.cx(), it.box.cy()
	arcs := false
	for _, k := range between {
		if r := k.param("connRout", ""); k.connector() && k.param("dim", "2D") != "1D" && (r == "curve" || r == "longCurve") {
			arcs = true
		}
	}
	if arcs && n > 1 {
		// The ring is part of the picture: nodes and ring are centred together.
		outer := radius + float64(0.1*w)
		x0, y0, x1, y1 := -outer, -outer, outer, outer
		for i := range n {
			a := radians(start + float64(float64(i)*step))
			kx, ky := float64(radius*math.Sin(a)), -float64(radius*math.Cos(a))
			x0, y0 = min(x0, kx-float64(w/2)), min(y0, ky-float64(h/2))
			x1, y1 = max(x1, kx+float64(w/2)), max(y1, ky+float64(h/2))
		}
		fit := min(1, it.box.w/(x1-x0), it.box.h/(y1-y0))
		w, h, radius = float64(w*fit), float64(h*fit), float64(radius*fit)
		cx -= float64((x0 + x1) * fit / 2)
		cy -= float64((y0 + y1) * fit / 2)
		for _, k := range between {
			k.ring = &ring{cx, cy, radius}
		}
	}
	if centre != nil {
		if err := x.place(centre, rect{cx - float64(w/2), cy - float64(h/2), w, h}); err != nil {
			return err
		}
	}
	for i, k := range nodes {
		a := start + float64(float64(i)*step)
		kx := cx + float64(radius*math.Sin(radians(a)))
		ky := cy - float64(radius*math.Cos(radians(a)))
		if it.param("rotPath", "") == "alongPath" {
			k.rot = math.Mod(a, 360)
		}
		if err := x.place(k, rect{kx - float64(w/2), ky - float64(h/2), w, h}); err != nil {
			return err
		}
	}
	for _, k := range between {
		side := float64(radius * math.Abs(math.Sin(radians(step)/2)))
		if err := x.place(k, rect{cx, cy, side, side}); err != nil {
			return err
		}
	}
	return nil
}

// pyramid stacks levels of equal height whose widths grow by equal steps from
// the narrow end; linDir fromB puts the first node there, at the top.
func (x *expander) pyramid(it *item) error {
	levels, between := split(it.kids)
	n := len(levels)
	if n == 0 {
		return x.composite(it)
	}
	inverted := it.param("linDir", "fromB") == "fromT"
	W, H := it.box.w, it.box.h
	h := H / float64(n)
	step := W / float64(2*n)
	for i, k := range levels {
		from := i + 1
		if inverted {
			from = n - i
		}
		w := float64(W*float64(from)) / float64(n)
		box := rect{it.box.x + float64((W-w)/2), it.box.y + float64(float64(i)*h), w, h}
		if err := x.level(it, k, box); err != nil {
			return err
		}
		// Trapezoids continue each other's sides.
		if err := x.slope(k, step, inverted); err != nil {
			return err
		}
	}
	for _, k := range between {
		if err := x.place(k, rect{it.box.x, it.box.y, 0, 0}); err != nil {
			return err
		}
	}
	return nil
}

// level gives a level its box. A level that is a composite of a trapezoid, its
// text and accent boxes is arranged by the pyramid, not by its own
// constraints: the parameters name the parts (21.4.7.49, pyraLvlNode).
func (x *expander) level(pyramid, it *item, box rect) error {
	if pyramid.param("pyraLvlNode", "") == "" || len(it.kids) == 0 {
		return x.place(it, box)
	}
	it.box, it.placed = box, true
	if err := x.apply(it); err != nil {
		return err
	}
	accent := func(k *item) bool {
		return k.name == pyramid.param("pyraAcctBkgdNode", "") || k.name == pyramid.param("pyraAcctTxNode", "")
	}
	for _, k := range it.kids {
		at := box
		if accent(k) {
			// Beside the level, out to the widest one.
			ratio, ok := pyramid.prop("pyraAcctRatio")
			if !ok || ratio <= 0 || ratio > 0.9 {
				ratio = 0.32
			}
			at.w = float64(pyramid.box.w * ratio)
			if pyramid.param("pyraAcctPos", "aft") == "aft" {
				at.x = pyramid.box.x + pyramid.box.w - at.w
			} else {
				at.x = pyramid.box.x
			}
		}
		if err := x.place(k, at); err != nil {
			return err
		}
	}
	return nil
}

func (x *expander) slope(it *item, inset float64, inverted bool) error {
	if err := x.spend(1); err != nil {
		return err
	}
	if it.shape != nil && it.shape.geometry == "trapezoid" {
		if side := min(it.box.w, it.box.h); side > 0 {
			adj := math.Round(float64(min(inset, it.box.w/2)/side) * 100000)
			it.adjust = []drawing.Guide{{Name: "adj", Formula: "val " + strconv.Itoa(int(min(adj, 1e9)))}}
		}
		if inverted {
			it.rot = 180
		}
	}
	for _, k := range it.kids {
		if err := x.slope(k, inset, inverted); err != nil {
			return err
		}
	}
	return nil
}

// ---- hierarchy ---------------------------------------------------------

// tree is a measured subtree: its size and where its parts are, relative to
// its top left corner. root is the box that a line from above joins.
type tree struct {
	w, h  float64
	root  rect
	parts []part
}

type part struct {
	it *item
	r  rect
}

func (t *tree) shift(dx, dy float64) {
	for i := range t.parts {
		t.parts[i].r.x += dx
		t.parts[i].r.y += dy
	}
	t.root.x += dx
	t.root.y += dy
}

func (it *item) gap(name string, or float64) float64 {
	if v, ok := it.inherited(name); ok {
		return max(0, v)
	}
	return or
}

// hierarchy arranges a whole tree of hierRoot and hierChild nodes, then
// shrinks it to the box if need be.
func (x *expander) hierarchy(it *item, box rect) error {
	t, err := x.measure(it, box.w, box.h)
	if err != nil {
		return err
	}
	s := 1.0
	if t.w > box.w && t.w > 0 {
		s = box.w / t.w
	}
	if t.h > box.h && t.h > 0 {
		s = min(s, box.h/t.h)
	}
	dx := box.x + float64((box.w-float64(t.w*s))/2)
	dy := box.y + float64((box.h-float64(t.h*s))/2)
	it.box, it.placed = box, true
	for _, p := range t.parts {
		r := rect{dx + float64(p.r.x*s), dy + float64(p.r.y*s), float64(p.r.w * s), float64(p.r.h * s)}
		if p.it.connector() || hierarchical(p.it.alg) {
			p.it.box, p.it.placed = r, true
			continue
		}
		if err := x.place(p.it, r); err != nil {
			return err
		}
	}
	return nil
}

func (x *expander) measure(it *item, W, H float64) (tree, error) {
	if err := x.spend(1); err != nil {
		return tree{}, err
	}
	if !hierarchical(it.alg) {
		w, ok := it.prop("w")
		if !ok {
			w = W
		}
		h, ok := it.prop("h")
		if !ok {
			h = H
		}
		r := rect{w: max(0, w), h: max(0, h)}
		return tree{w: r.w, h: r.h, root: r, parts: []part{{it, r}}}, nil
	}
	// The constraints see the whole frame.
	it.box, it.placed = rect{w: W, h: H}, true
	if err := x.apply(it); err != nil {
		return tree{}, err
	}
	it.placed = false
	var blocks []tree
	var tops []part // the boxes of a hierRoot itself
	var lines []part
	for _, k := range it.kids {
		if k.connector() {
			lines = append(lines, part{it: k})
			continue
		}
		if k.alg == "sp" && len(k.kids) == 0 && (k.shape == nil || k.shape.geometry == "") {
			continue
		}
		t, err := x.measure(k, W, H)
		if err != nil {
			return tree{}, err
		}
		if it.alg == "hierRoot" && !hierarchical(k.alg) {
			tops = append(tops, part{k, t.root})
		} else if len(t.parts) > 0 {
			blocks = append(blocks, t)
		}
	}
	var out tree
	if it.alg == "hierChild" {
		out = it.spread(blocks, W, H)
	} else {
		out = it.under(tops, blocks, W, H)
	}
	out.parts = append(out.parts, lines...)
	return out, x.spend(len(out.parts))
}

// spread puts the sub-trees of a hierChild side by side, or one below another.
func (it *item) spread(blocks []tree, W, H float64) tree {
	dir := it.param("linDir", "fromL")
	down := dir == "fromT" || dir == "fromB"
	if dir == "fromR" || dir == "fromB" {
		slices.Reverse(blocks)
	}
	var out tree
	if len(blocks) == 0 {
		return out
	}
	gap := it.gap("sibSp", float64(0.2*min(blocks[0].root.w, blocks[0].root.h*2)))
	for _, b := range blocks {
		if down {
			out.w = max(out.w, b.w)
		} else {
			out.h = max(out.h, b.h)
		}
	}
	at := 0.0
	for i, b := range blocks {
		if i > 0 {
			at += gap
		}
		if down {
			if it.param("chAlign", "l") == "r" {
				b.shift(out.w-b.w, at)
			} else {
				b.shift(0, at)
			}
			at += b.h
		} else {
			if it.param("chAlign", "t") == "b" {
				b.shift(at, out.h-b.h)
			} else {
				b.shift(at, 0)
			}
			at += b.w
		}
		out.parts = append(out.parts, b.parts...)
		if i == 0 {
			out.root = b.root
		}
		// The span of the children's own boxes, which a parent centres over.
		r := b.root
		x0, y0 := min(out.root.x, r.x), min(out.root.y, r.y)
		out.root = rect{x0, y0, max(out.root.x+out.root.w, r.x+r.w) - x0, max(out.root.y+out.root.h, r.y+r.h) - y0}
	}
	if down {
		out.h = at
	} else {
		out.w = at
	}
	return out
}

// under puts the sub-trees of a hierRoot below, above or beside its own box,
// as hierAlign says.
func (it *item) under(tops []part, blocks []tree, W, H float64) tree {
	var root rect
	for _, p := range tops {
		root.w, root.h = max(root.w, p.r.w), max(root.h, p.r.h)
	}
	// The blocks, assistants and the rest, stack.
	var below tree
	gapDown := it.gap("sp", float64(0.3*root.h))
	for _, b := range blocks {
		below.w = max(below.w, b.w)
	}
	for _, b := range blocks {
		if below.h > 0 {
			below.h += gapDown
		}
		dx := float64((below.w - b.w) / 2)
		b.shift(dx, below.h)
		if len(below.parts) == 0 {
			below.root = b.root
		}
		below.parts = append(below.parts, b.parts...)
		below.h += b.h
	}
	align := it.param("hierAlign", "tCtrCh")
	if len(align) < 2 {
		align = "tCtrCh"
	}
	var out tree
	var bx, by float64
	switch {
	case len(below.parts) == 0:
		out.w, out.h = root.w, root.h
	case align[0] == 'l' || align[0] == 'r':
		gap := it.gap("sp", float64(0.3*root.w))
		out.w, out.h = root.w+gap+below.w, max(root.h, below.h)
		root.y = float64((out.h - root.h) / 2)
		if align == "lCtrCh" || align == "rCtrCh" {
			root.y = max(0, min(below.root.cy()+float64((out.h-below.h)/2)-float64(root.h/2), out.h-root.h))
		}
		by = float64((out.h - below.h) / 2)
		if align[0] == 'l' {
			bx = root.w + gap
		} else {
			root.x = below.w + gap
		}
	case align == "tL" || align == "tR" || align == "bL" || align == "bR":
		indent := float64(0.25 * root.w)
		out.w, out.h = max(root.w, indent+below.w), root.h+gapDown+below.h
		if align[1] == 'L' {
			bx = indent
		} else {
			root.x, bx = out.w-root.w, out.w-indent-below.w
		}
		by = root.h + gapDown
		if align[0] == 'b' {
			root.y, by = below.h+gapDown, 0
		}
	default:
		centre := below.root.cx()
		if align == "tCtrDes" || align == "bCtrDes" {
			centre = float64(below.w / 2)
		}
		rx := centre - float64(root.w/2)
		left := min(0, rx)
		root.x, bx = rx-left, -left
		out.w, out.h = max(root.x+root.w, bx+below.w), root.h+gapDown+below.h
		by = root.h + gapDown
		if align[0] == 'b' {
			root.y, by = below.h+gapDown, 0
		}
	}
	below.shift(bx, by)
	for _, p := range tops {
		out.parts = append(out.parts, part{p.it, rect{root.x, root.y, p.r.w, p.r.h}})
	}
	out.parts = append(out.parts, below.parts...)
	out.root = root
	return out
}
