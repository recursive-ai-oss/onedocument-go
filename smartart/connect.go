package smartart

import (
	"math"

	"recursiveai.org/go/onedocument/drawing"
)

// Connectors are placed once every node they join has its box (21.4.7.1,
// conn).

type links struct {
	// primary is the node that stands for a point: the first that has a shape.
	primary map[*dnode]*item
	conns   []*item
}

func (l *links) collect(it *item) {
	if it.connector() {
		l.conns = append(l.conns, it)
		return
	}
	if (it.pt.typ == "node" || it.pt.typ == "asst") && it.placed && it.shape != nil && it.shape.geometry != "" && !it.shape.hide {
		if _, ok := l.primary[it.pt]; !ok {
			l.primary[it.pt] = it
		}
	}
	for _, k := range it.kids {
		l.collect(k)
	}
}

func (x *expander) connect(root *item) error {
	l := &links{primary: map[*dnode]*item{}}
	l.collect(root)
	for _, c := range l.conns {
		if err := x.connector(l, c); err != nil {
			return err
		}
	}
	return nil
}

// joinable reports a node a connector can start or end at.
func (it *item) joinable() bool {
	return !it.spacer() && (it.shape != nil && it.shape.geometry != "" || len(it.kids) > 0 || len(it.of) > 0)
}

// ends finds what a connector joins: along the tree for the transitions of a
// hierarchy, else the nodes before and after it.
func (x *expander) ends(l *links, c *item) (from, to *item, wraps bool, err error) {
	parent := c.parent
	if parent == nil {
		return nil, nil, false, nil
	}
	pt := c.pt
	inTree := pt.typ == "parTrans"
	for p := parent; p != nil; p = p.parent {
		inTree = inTree || hierarchical(p.alg)
	}
	if inTree {
		node := pt
		if node.of != nil {
			node = node.of
		}
		if pt.typ == "sibTrans" {
			if p := node.parent; p != nil && node.index+1 < len(p.kids) {
				return l.primary[node], l.primary[p.kids[node.index+1]], false, nil
			}
			return nil, nil, false, nil
		}
		if node.parent != nil {
			return l.primary[node.parent], l.primary[node], false, nil
		}
		return nil, nil, false, nil
	}
	if err := x.spend(len(parent.kids)); err != nil {
		return nil, nil, false, err
	}
	at := -1
	for i, k := range parent.kids {
		if k == c {
			at = i
			break
		}
	}
	for i := at - 1; i >= 0 && from == nil; i-- {
		if parent.kids[i].joinable() {
			from = parent.kids[i]
		}
	}
	for i := at + 1; i < len(parent.kids) && to == nil; i++ {
		if parent.kids[i].joinable() {
			to = parent.kids[i]
		}
	}
	// After the last node a cycle leads back to the first.
	if to == nil && parent.alg == "cycle" {
		skip := parent.param("ctrShpMap", "none") == "fNode"
		for _, k := range parent.kids {
			if k.joinable() {
				if skip {
					skip = false
					continue
				}
				if k != from {
					to, wraps = k, true
				}
				break
			}
		}
	}
	return from, to, wraps, nil
}

func (it *item) elliptic() bool {
	return it.shape != nil && (it.shape.geometry == "ellipse" || it.shape.geometry == "pie" || it.shape.geometry == "donut")
}

// reach is how far from the centre of a node its edge is along a unit vector.
func (it *item) reach(ux, uy float64) float64 {
	hw, hh := it.box.w/2, it.box.h/2
	if hw <= 0 || hh <= 0 {
		return 0
	}
	if it.elliptic() {
		a, b := ux/hw, uy/hh
		return 1 / math.Sqrt(float64(a*a)+float64(b*b))
	}
	t := math.Inf(1)
	if ux != 0 {
		t = hw / math.Abs(ux)
	}
	if uy != 0 {
		t = min(t, hh/math.Abs(uy))
	}
	return t
}

func (x *expander) connector(l *links, c *item) error {
	from, to, _, err := x.ends(l, c)
	if err != nil {
		return err
	}
	if !c.placed {
		c.box, c.placed = rect{}, true
	}
	// Constraints of the connector see the room it was given.
	if from != nil && to != nil && c.box.w <= 0 {
		dx, dy := to.box.cx()-from.box.cx(), to.box.cy()-from.box.cy()
		if d := math.Sqrt(float64(dx*dx) + float64(dy*dy)); d > 0 {
			ux, uy := dx/d, dy/d
			free := max(0, d-from.reach(ux, uy)-to.reach(ux, uy))
			c.box = rect{from.box.cx(), from.box.cy(), free, free}
		}
	}
	if err := x.apply(c); err != nil {
		return err
	}
	if diam, ok := c.prop("diam"); ok && diam > 0 && c.ring == nil && c.param("connRout", "") == "curve" && c.param("dim", "2D") != "1D" {
		a, err := x.sibling(c, c.param("srcNode", ""))
		if err != nil {
			return err
		}
		b, err := x.sibling(c, c.param("dstNode", ""))
		if err != nil {
			return err
		}
		if a != nil && b != nil {
			c.arcThrough(a, b, diam/2)
			return nil
		}
	}
	if c.param("dim", "2D") == "1D" {
		// A line may join a part of the node rather than what is seen of it.
		if from, err = x.part(from, c.param("srcNode", "")); err != nil {
			return err
		}
		if to, err = x.part(to, c.param("dstNode", "")); err != nil {
			return err
		}
		c.lineBetween(from, to)
	} else if c.ring != nil && from != nil && to != nil {
		c.arcBetween(from, to)
	} else {
		c.arrowBetween(from, to)
	}
	for _, k := range c.kids {
		if err := x.place(k, c.box); err != nil {
			return err
		}
	}
	return nil
}

func (it *item) share(name string, or float64) float64 {
	if v, ok := it.shares[name]; ok {
		return max(0, min(v, 0.5))
	}
	return or
}

// part is the layout node a connector's srcNode or dstNode names among those
// beside and under a node, or the node itself when there is none (21.4.7.49).
func (x *expander) part(it *item, name string) (*item, error) {
	if it == nil || name == "" || it.name == name {
		return it, nil
	}
	around := it.kids
	if it.parent != nil {
		around = it.parent.kids
	}
	for _, k := range around {
		if err := x.spend(1); err != nil {
			return nil, err
		}
		if k.name == name && k.pt == it.pt && k.placed {
			return k, nil
		}
	}
	return it, nil
}

// sibling is the node of a name beside a connector, nil when there is none.
func (x *expander) sibling(c *item, name string) (*item, error) {
	if c.parent == nil || name == "" {
		return nil, nil
	}
	for _, k := range c.parent.kids {
		if err := x.spend(1); err != nil {
			return nil, err
		}
		if k.name == name && k.placed {
			return k, nil
		}
	}
	return nil, nil
}

// arcThrough bends a block arrow along the circle of a radius that runs
// through the top left corners of two nodes, the shorter way round. Its
// thickness, head and box are shares of the connector's height, measured on
// the drawings Office stores.
func (c *item) arcThrough(a, b *item, radius float64) {
	h, ok := c.prop("h")
	if !ok || h <= 0 || h > radius {
		h = float64(0.2 * radius)
	}
	// The arrow points at the end the definition gives it.
	reversed := c.param("begSty", "noArr") == "arr" && c.param("endSty", "noArr") != "arr"
	if reversed {
		a, b = b, a
	}
	// The centre lies off the middle of the chord; turning clockwise from a
	// to b, it is to the right of the way there.
	dx, dy := b.box.x-a.box.x, b.box.y-a.box.y
	chord := math.Sqrt(float64(dx*dx) + float64(dy*dy))
	var cx, cy, from, to float64
	if chord < 0.5 {
		// One point: the circle hangs from it.
		cx, cy, from, to = a.box.x, a.box.y+radius, -90, 270
	} else {
		radius = max(radius, chord/2)
		off := math.Sqrt(max(0, float64(radius*radius)-float64(float64(chord*chord)/4)))
		if reversed {
			off = -off
		}
		cx = float64((a.box.x+b.box.x)/2) - float64(off*dy/chord)
		cy = float64((a.box.y+b.box.y)/2) + float64(off*dx/chord)
		from = float64(math.Atan2(a.box.y-cy, a.box.x-cx)*180) / math.Pi
		to = float64(math.Atan2(b.box.y-cy, b.box.x-cx)*180) / math.Pi
	}
	head := float64(h/2/radius) * 180 / math.Pi
	side := float64(2*radius) + float64(1.3*h)
	c.box = rect{cx - float64(side/2), cy - float64(side/2), side, side}
	c.geometry, c.rot = "circularArrow", 0
	start, end := from, to-head
	if reversed {
		c.geometry = "leftCircularArrow"
		start, end = to, from+head
		head = -head
	}
	share := func(f float64) string { return "val " + formatInt(math.Round(float64(f*h/side*100000))) }
	turn := func(a float64) string { return "val " + formatInt(math.Round(float64(math.Mod(a+720, 360)*60000))) }
	c.adjust = []drawing.Guide{
		{Name: "adj1", Formula: share(0.6)}, {Name: "adj2", Formula: "val " + formatInt(math.Round(float64(head*60000)))},
		{Name: "adj3", Formula: turn(end)}, {Name: "adj4", Formula: turn(start)},
		{Name: "adj5", Formula: share(0.7)},
	}
}

// arrowBetween sizes a block arrow: the distance between the two edges less
// begPad and endPad.
func (c *item) arrowBetween(from, to *item) {
	c.geometry = "rightArrow"
	if c.shape != nil && c.shape.geometry != "" && c.shape.geometry != "conn" {
		c.geometry = c.shape.geometry
	}
	begin, end := c.share("begPad", 0), c.share("endPad", 0)
	var ux, uy, ax, ay, dist float64
	if from != nil && to != nil {
		dx, dy := to.box.cx()-from.box.cx(), to.box.cy()-from.box.cy()
		d := math.Sqrt(float64(dx*dx) + float64(dy*dy))
		if d <= 0 {
			c.box.w, c.box.h = 0, 0
			return
		}
		ux, uy = dx/d, dy/d
		r1, r2 := from.reach(ux, uy), to.reach(ux, uy)
		ax, ay = from.box.cx()+float64(ux*r1), from.box.cy()+float64(uy*r1)
		dist = max(0, d-r1-r2)
	} else {
		// Nothing to lead to: along the flow, in the room given.
		ux = 1
		if p := c.parent; p != nil && p.param("linDir", "") == "fromT" {
			ux, uy = 0, 1
		}
		dist = c.box.w
		if uy != 0 {
			dist = c.box.h
		}
		ax, ay = c.box.cx()-float64(ux*dist/2), c.box.cy()-float64(uy*dist/2)
	}
	length := float64(dist * max(0, 1-begin-end))
	thick, ok := c.prop("h")
	if !ok || thick <= 0 {
		thick = float64(0.6 * dist)
	}
	if from != nil && to != nil {
		// No thicker than what it joins is high or wide.
		thick = min(thick, max(from.box.w, from.box.h), max(to.box.w, to.box.h))
		if uy == 0 {
			thick = min(thick, from.box.h, to.box.h)
		}
	}
	mid := float64(begin*dist) + float64(length/2)
	cx, cy := ax+float64(ux*mid), ay+float64(uy*mid)
	c.box = rect{cx - float64(length/2), cy - float64(thick/2), length, thick}
	c.rot = math.Mod(float64(math.Atan2(uy, ux)*180)/math.Pi+360, 360)
}

// arcBetween makes the arrow that runs along the ring from one node to the
// next: a circularArrow whose box is the square round the ring.
func (c *item) arcBetween(from, to *item) {
	g := c.ring
	if g.radius <= 0 {
		c.box.w, c.box.h = 0, 0
		return
	}
	thick, ok := c.prop("h")
	if !ok || thick <= 0 || thick > g.radius/2 {
		thick = float64(0.2 * min(from.box.w, g.radius))
	}
	// Angles of the preset run clockwise from three o'clock. The arrow stops
	// short of the nodes by what they take of the ring.
	angle := func(it *item) float64 {
		return float64(math.Atan2(it.box.cy()-g.y, it.box.cx()-g.x)*180) / math.Pi
	}
	gap := float64(math.Asin(min(1, min(from.box.w, from.box.h)/float64(2*g.radius)))*180) / math.Pi
	turn := func(a float64) string { return formatInt(math.Round(float64(math.Mod(a+720, 360) * 60000))) }
	a, b := angle(from), angle(to)
	// A cycle that runs the other way is drawn from the far end.
	if math.Mod(b-a+720, 360) > 180 && c.parent != nil && number(c.parent.param("spanAng", ""), 360) < 0 {
		a, b = b, a
	}
	side := float64(2*g.radius) + float64(1.3*thick)
	// The head does not leave the cycle's own box.
	if p := c.parent; p != nil {
		room := 2 * min(g.x-p.box.x, p.box.x+p.box.w-g.x, g.y-p.box.y, p.box.y+p.box.h-g.y)
		if room >= 2*g.radius {
			side = min(side, room)
		}
	}
	c.box = rect{g.x - float64(side/2), g.y - float64(side/2), side, side}
	c.geometry, c.rot = "circularArrow", 0
	share := func(f float64) string { return formatInt(math.Round(float64(f * thick / side * 100000))) }
	c.adjust = []drawing.Guide{
		{Name: "adj1", Formula: "val " + share(0.6)}, {Name: "adj3", Formula: "val " + turn(b-gap)},
		{Name: "adj4", Formula: "val " + turn(a+gap)}, {Name: "adj5", Formula: "val " + share(0.7)},
	}
}

// sidePoint is a named connection point of a node (21.4.7.11).
func sidePoint(r rect, name string) (float64, float64) {
	x, y := r.cx(), r.cy()
	switch name {
	case "tCtr":
		y = r.y
	case "bCtr":
		y = r.y + r.h
	case "midL":
		x = r.x
	case "midR":
		x = r.x + r.w
	case "tL":
		x, y = r.x, r.y
	case "tR":
		x, y = r.x+r.w, r.y
	case "bL":
		x, y = r.x, r.y+r.h
	case "bR":
		x, y = r.x+r.w, r.y+r.h
	}
	return x, y
}

// facing picks, of the points a parameter allows, the one nearest to another
// node; "auto" and no value choose among the middles of the four sides.
func facing(r rect, allowed []string, other rect) (name string, x, y float64) {
	if len(allowed) == 0 || allowed[0] == "auto" || allowed[0] == "radial" {
		allowed = []string{"bCtr", "tCtr", "midL", "midR"}
	}
	if len(allowed) > 8 {
		allowed = allowed[:8]
	}
	best := math.Inf(1)
	for _, a := range allowed {
		px, py := sidePoint(r, a)
		dx, dy := px-other.cx(), py-other.cy()
		if d := float64(dx*dx) + float64(dy*dy); d < best {
			best, name, x, y = d, a, px, py
		}
	}
	return name, x, y
}

// lineBetween routes a line: straight, or in right angles.
func (c *item) lineBetween(from, to *item) {
	if from == nil || to == nil {
		c.box.w, c.box.h = 0, 0
		return
	}
	fields := func(name string) []string { return fieldsOf(c.param(name, "")) }
	sn, sx, sy := facing(from.box, fields("begPts"), to.box)
	en, ex, ey := facing(to.box, fields("endPts"), from.box)
	path := [][2]float64{{sx, sy}, {ex, ey}}
	if r := c.param("connRout", "stra"); r != "stra" && math.Abs(sx-ex) > 0.5 && math.Abs(sy-ey) > 0.5 {
		vertical := func(n string) bool { return n == "tCtr" || n == "bCtr" }
		switch {
		case vertical(sn) && vertical(en):
			mid := float64((sy + ey) / 2)
			path = [][2]float64{{sx, sy}, {sx, mid}, {ex, mid}, {ex, ey}}
		case vertical(sn):
			path = [][2]float64{{sx, sy}, {sx, ey}, {ex, ey}}
		case vertical(en):
			path = [][2]float64{{sx, sy}, {ex, sy}, {ex, ey}}
		default:
			mid := float64((sx + ex) / 2)
			path = [][2]float64{{sx, sy}, {mid, sy}, {mid, ey}, {ex, ey}}
		}
	}
	// A straight line at a slant is a level one, turned.
	if c.param("connRout", "stra") == "stra" && math.Abs(sx-ex) > 0.5 && math.Abs(sy-ey) > 0.5 {
		dx, dy := ex-sx, ey-sy
		length := math.Sqrt(float64(dx*dx) + float64(dy*dy))
		mx, my := float64((sx+ex)/2), float64((sy+ey)/2)
		c.box = rect{mx - float64(length/2), my, length, 0}
		c.rot = float64(math.Atan2(dy, dx)*180) / math.Pi
		c.path = [][2]float64{{c.box.x, my}, {c.box.x + length, my}}
		c.geometry = "custom"
		c.head, c.tail = c.param("begSty", "noArr") == "arr", c.param("endSty", "noArr") == "arr"
		return
	}
	x0, y0, x1, y1 := sx, sy, sx, sy
	for _, p := range path {
		x0, y0, x1, y1 = min(x0, p[0]), min(y0, p[1]), max(x1, p[0]), max(y1, p[1])
	}
	// PowerPoint gives an elbow that runs all but straight down a box 0.1 inch
	// wide, about the point it starts from.
	if c.param("connRout", "stra") == "bend" && x1-x0 < 7.2 && y1-y0 >= 7.2 {
		x0, x1 = sx-3.6, sx+3.6
	}
	c.box = rect{x0, y0, x1 - x0, y1 - y0}
	c.path, c.geometry = path, "custom"
	c.head, c.tail = c.param("begSty", "noArr") == "arr", c.param("endSty", "noArr") == "arr"
}
