package drawing

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// PathOp is a segment of an outline. Arcs are turned into cubic curves.
type PathOp uint8

// The segments, and how many points of a [PathSegment] each uses.
const (
	MoveTo    PathOp = iota + 1 // one point
	LineTo                      // one point
	QuadTo                      // a control point and the end
	CubicTo                     // two control points and the end
	ClosePath                   // none

	arcTo // only in a Geometry
)

// PointF is a point of an outline, in EMU from the top left of the shape.
type PointF struct{ X, Y float64 }

// PathSegment is one step of an outline.
type PathSegment struct {
	Op     PathOp
	Points [3]PointF
}

// OutlinePath is one path of a shape.
type OutlinePath struct {
	// Fill says how the shape's fill applies to the path: "norm", "none",
	// "lighten", "lightenLess", "darken" or "darkenLess".
	Fill string
	// Stroke reports whether the shape's line is drawn along the path.
	Stroke bool
	// Extrusion reports whether the path may be extruded in three dimensions.
	Extrusion bool
	Segments  []PathSegment
}

// RectF is a rectangle in EMU from the top left of the shape.
type RectF struct{ Left, Top, Right, Bottom float64 }

// ConnectionSite is where a connector attaches, and the direction it leaves
// in, in 60,000ths of a degree.
type ConnectionSite struct {
	At    PointF
	Angle float64
}

// Outline is a geometry evaluated at a size.
type Outline struct {
	Paths []OutlinePath
	// TextRect is where the shape's text goes: the whole box when the
	// geometry does not say.
	TextRect    RectF
	Connections []ConnectionSite
	// Defects lists what could not be evaluated; such values are 0.
	Defects []diag.Defect
}

type pathCommand struct {
	op   PathOp
	args []string // coordinates, or wR hR stAng swAng for an arc
}

type geometryPath struct {
	width, height float64 // of the path's own coordinates; 0 means EMU
	fill          string
	stroke, extr  bool
	commands      []pathCommand
}

type connection struct{ angle, x, y string }

// Geometry is the outline of a shape as formulas of its size: a preset shape
// or custom geometry (ECMA-376 Part 1, 20.1.9). It is immutable.
type Geometry struct {
	adjust, guides []Guide
	connections    []connection
	textRect       [4]string
	paths          []geometryPath
}

// Adjustments returns the adjust values the geometry declares, with their
// default formulas.
func (g *Geometry) Adjustments() []Guide { return slices.Clone(g.adjust) }

// PresetNames returns the names of the preset shapes, sorted.
func PresetNames() []string {
	names := make([]string, 0, len(presetShapes))
	for name := range presetShapes {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// AdjustNames returns the adjust value names that a preset shape declares. A
// shape may give values for these names only: PowerPoint does not open a file
// with others. It reports false for an unknown preset.
func AdjustNames(preset string) ([]string, bool) {
	g, ok := LookupPreset(preset)
	if !ok {
		return nil, false
	}
	names := make([]string, len(g.adjust))
	for i, a := range g.adjust {
		names[i] = a.Name
	}
	return names, true
}

// LookupPreset returns the geometry of a preset shape (ST_ShapeType), such as
// "roundRect".
func LookupPreset(name string) (*Geometry, bool) {
	data, ok := presetShapes[name]
	if !ok {
		return nil, false
	}
	g := &Geometry{}
	for line := range strings.SplitSeq(data, "\n") {
		f := strings.Fields(line)
		switch f[0] {
		case "a":
			g.adjust = append(g.adjust, Guide{f[1], strings.Join(f[2:], " ")})
		case "g":
			g.guides = append(g.guides, Guide{f[1], strings.Join(f[2:], " ")})
		case "c":
			g.connections = append(g.connections, connection{f[1], f[2], f[3]})
		case "r":
			g.textRect = [4]string(f[1:])
		case "p":
			w, _ := strconv.ParseFloat(f[1], 64)
			h, _ := strconv.ParseFloat(f[2], 64)
			g.paths = append(g.paths, geometryPath{width: w, height: h, fill: f[3], stroke: f[4] == "1", extr: f[5] == "1"})
		default:
			p := &g.paths[len(g.paths)-1]
			p.commands = append(p.commands, pathCommand{presetOps[f[0]], f[1:]})
		}
	}
	return g, true
}

var presetOps = map[string]PathOp{"m": MoveTo, "l": LineTo, "q": QuadTo, "b": CubicTo, "z": ClosePath, "A": arcTo}

var pathElements = map[string]struct {
	op     PathOp
	points int
}{"moveTo": {MoveTo, 1}, "lnTo": {LineTo, 1}, "quadBezTo": {QuadTo, 2}, "cubicBezTo": {CubicTo, 3}, "close": {ClosePath, 0}, "arcTo": {arcTo, 0}}

// ParseCustomGeometry reads a:custGeom. The guides, paths, path commands and
// connection sites together are bounded by the MaxGeometryItems of lim.
func ParseCustomGeometry(n markup.Node, lim diag.Limits) (*Geometry, error) {
	if dmlName(n) != "custGeom" {
		return nil, diag.NewError(diag.ErrFormat, "drawing.not-geometry", diag.Location{}, "the element is not custom geometry")
	}
	maxItems := lim.WithDefaults().MaxGeometryItems
	items := 0
	full := func() bool { items++; return items > maxItems }
	exceeded := &diag.LimitError{Limit: "MaxGeometryItems", Max: int64(maxItems)}
	g := &Geometry{}
	for _, list := range []struct {
		name string
		into *[]Guide
	}{{"avLst", &g.adjust}, {"gdLst", &g.guides}} {
		for gd := range dml(n, list.name).Elements() {
			if dmlName(gd) != "gd" {
				continue
			}
			if full() {
				return nil, exceeded
			}
			*list.into = append(*list.into, Guide{attr(gd, "name"), attr(gd, "fmla")})
		}
	}
	for c := range dml(n, "cxnLst").Elements() {
		if dmlName(c) != "cxn" {
			continue
		}
		if full() {
			return nil, exceeded
		}
		pos := dml(c, "pos")
		g.connections = append(g.connections, connection{attr(c, "ang"), attr(pos, "x"), attr(pos, "y")})
	}
	if r := dml(n, "rect"); !r.IsZero() {
		g.textRect = [4]string{attr(r, "l"), attr(r, "t"), attr(r, "r"), attr(r, "b")}
	}
	for p := range dml(n, "pathLst").Elements() {
		if dmlName(p) != "path" {
			continue
		}
		if full() {
			return nil, exceeded
		}
		path := geometryPath{
			width: float64(emuAttr(p, "w").Value), height: float64(emuAttr(p, "h").Value),
			fill: str(p, "fill").Or("norm"), stroke: boolAttr(p, "stroke").Or(true), extr: boolAttr(p, "extrusionOk").Or(true),
		}
		for c := range p.Elements() {
			kind, ok := pathElements[dmlName(c)]
			if !ok {
				continue
			}
			if full() {
				return nil, exceeded
			}
			cmd := pathCommand{op: kind.op}
			if kind.op == arcTo {
				cmd.args = []string{attr(c, "wR"), attr(c, "hR"), attr(c, "stAng"), attr(c, "swAng")}
			}
			for pt := range c.Elements() {
				if dmlName(pt) == "pt" && len(cmd.args) < 2*kind.points {
					cmd.args = append(cmd.args, attr(pt, "x"), attr(pt, "y"))
				}
			}
			for len(cmd.args) < 2*kind.points {
				cmd.args = append(cmd.args, "0")
			}
			path.commands = append(path.commands, cmd)
		}
		g.paths = append(g.paths, path)
	}
	return g, nil
}

// GeometryOf returns the geometry that an a:prstGeom or a:custGeom element
// stands for, such as [Shape.Geometry], and the adjust values to evaluate it
// with. An unknown preset is [diag.ErrUnsupported].
func GeometryOf(n markup.Node, lim diag.Limits) (*Geometry, []Guide, error) {
	if dmlName(n) != "prstGeom" {
		g, err := ParseCustomGeometry(n, lim)
		return g, nil, err
	}
	name := attr(n, "prst")
	g, ok := LookupPreset(name)
	if !ok {
		return nil, nil, diag.NewError(diag.ErrUnsupported, "drawing.unknown-preset", diag.Location{}, "no preset shape is named "+strconv.Quote(name))
	}
	return g, adjustValues(n), nil
}

func adjustValues(prstGeom markup.Node) (adjust []Guide) {
	for gd := range dml(prstGeom, "avLst").Elements() {
		if dmlName(gd) == "gd" && len(adjust) < maxGuides {
			adjust = append(adjust, Guide{attr(gd, "name"), attr(gd, "fmla")})
		}
	}
	return adjust
}

// maxOutlineDefects bounds the defects of one evaluation.
const maxOutlineDefects = 100

type evaluator struct {
	values  map[string]float64
	defects []diag.Defect
}

func (e *evaluator) defect(code, message string) {
	if len(e.defects) < maxOutlineDefects {
		e.defects = append(e.defects, diag.Defect{Code: code, Severity: diag.Dropped, Message: message})
	}
}

// value returns a number or the value of a guide already evaluated.
func (e *evaluator) value(s string) float64 {
	if v, ok := e.values[s]; ok {
		return v
	}
	if s == "" {
		return 0
	}
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		return float64(v)
	}
	e.defect("drawing.unknown-reference", "no earlier guide is named "+strconv.Quote(s))
	return 0
}

func finite(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// The arguments each operator of a guide formula takes, 20.1.9.11.
var operators = map[string]int{"*/": 3, "+-": 3, "+/": 3, "?:": 3, "abs": 1, "at2": 2, "cat2": 3, "cos": 2,
	"max": 2, "min": 2, "mod": 3, "pin": 3, "sat2": 3, "sin": 2, "sqrt": 1, "tan": 2, "val": 1}

// formula evaluates a guide formula. Products are rounded before they are
// added, so that no processor fuses the two and results do not depend on it.
// Arguments beyond those of the operator are ignored: the preset definitions of
// the standard have some (circularArrow writes "+- xH 0 dxB 0").
func (e *evaluator) formula(f string) float64 {
	var token [4]string
	n := 0
	for s := range strings.FieldsSeq(f) {
		if n < len(token) {
			token[n] = s
		}
		n++
	}
	args, ok := operators[token[0]]
	if !ok || n < args+1 {
		e.defect("drawing.bad-guide", "not a guide formula: "+strconv.Quote(f[:min(len(f), 80)]))
		return 0
	}
	var x, y, z float64
	x = e.value(token[1])
	if args > 1 {
		y = e.value(token[2])
	}
	if args > 2 {
		z = e.value(token[3])
	}
	var r float64
	switch token[0] {
	case "*/":
		r = float64(x*y) / z
	case "+-":
		r = x + y - z
	case "+/":
		r = (x + y) / z
	case "?:":
		r = z
		if x > 0 {
			r = y
		}
	case "abs":
		r = math.Abs(x)
	case "at2":
		r = atan2(y, x)
	case "cat2":
		_, c := sincos(atan2(z, y))
		r = float64(x * c)
	case "cos":
		_, c := sincos(y)
		r = float64(x * c)
	case "max":
		r = max(x, y)
	case "min":
		r = min(x, y)
	case "mod":
		r = math.Sqrt(float64(x*x) + float64(y*y) + float64(z*z))
	case "pin":
		switch {
		case y < x:
			r = x
		case y > z:
			r = z
		default:
			r = y
		}
	case "sat2":
		s, _ := sincos(atan2(z, y))
		r = float64(x * s)
	case "sin":
		s, _ := sincos(y)
		r = float64(x * s)
	case "sqrt":
		r = math.Sqrt(x)
	case "tan":
		s, c := sincos(y)
		r = float64(x*s) / c
	case "val":
		r = x
	}
	return finite(r)
}

// builtins sets the guides that every shape has, 20.1.10.56.
func (e *evaluator) builtins(w, h float64) {
	v := e.values
	ss := min(w, h)
	v["w"], v["h"], v["l"], v["t"], v["r"], v["b"] = w, h, 0, 0, w, h
	v["hc"], v["vc"], v["ss"], v["ls"] = w/2, h/2, ss, max(w, h)
	for _, d := range []int{2, 3, 4, 5, 6, 8, 10, 12, 16, 32} {
		n := strconv.Itoa(d)
		v["wd"+n], v["hd"+n], v["ssd"+n] = w/float64(d), h/float64(d), ss/float64(d)
	}
	for name, deg := range map[string]float64{"cd2": 180, "cd4": 90, "cd8": 45, "3cd4": 270, "3cd8": 135, "5cd8": 225, "7cd8": 315,
		// Not in the list of the standard, but curvedLeftArrow uses it.
		"cd3": 120} {
		v[name] = deg * float64(Degree)
	}
}

// Evaluate returns the outline of the geometry at a size. An adjust value
// replaces the default of the same name; values for names the geometry does
// not declare are reported and ignored. Evaluation is deterministic and never
// fails: what cannot be worked out is 0 and is reported.
//
// A formula may refer only to guides before it, so guides cannot form loops.
func (g *Geometry) Evaluate(width, height EMU, adjust []Guide) Outline {
	e := &evaluator{values: map[string]float64{}}
	w, h := float64(width), float64(height)
	e.builtins(w, h)
	given := map[string]string{}
	for _, a := range adjust {
		if slices.ContainsFunc(g.adjust, func(d Guide) bool { return d.Name == a.Name }) {
			given[a.Name] = a.Formula
		} else {
			e.defect("drawing.unknown-adjust", "the shape has no adjust value named "+strconv.Quote(a.Name))
		}
	}
	for _, a := range g.adjust {
		f, ok := given[a.Name]
		if !ok {
			f = a.Formula
		}
		e.values[a.Name] = e.formula(f)
	}
	for _, gd := range g.guides {
		e.values[gd.Name] = e.formula(gd.Formula)
	}
	out := Outline{TextRect: RectF{0, 0, w, h}}
	if g.textRect != [4]string{} {
		r := g.textRect
		out.TextRect = RectF{e.value(r[0]), e.value(r[1]), e.value(r[2]), e.value(r[3])}
	}
	for _, c := range g.connections {
		out.Connections = append(out.Connections, ConnectionSite{PointF{e.value(c.x), e.value(c.y)}, e.value(c.angle)})
	}
	for _, p := range g.paths {
		out.Paths = append(out.Paths, e.path(p, w, h))
	}
	out.Defects = e.defects
	return out
}

func (e *evaluator) path(p geometryPath, w, h float64) OutlinePath {
	sx, sy := 1.0, 1.0
	if p.width > 0 {
		sx = w / p.width
	}
	if p.height > 0 {
		sy = h / p.height
	}
	out := OutlinePath{Fill: p.fill, Stroke: p.stroke, Extrusion: p.extr, Segments: []PathSegment{}}
	scale := func(q PointF) PointF { return PointF{float64(q.X * sx), float64(q.Y * sy)} }
	// The current point and the start of the figure, in path coordinates.
	var cur, start PointF
	for _, c := range p.commands {
		switch c.op {
		case arcTo:
			wR, hR := e.value(c.args[0]), e.value(c.args[1])
			cur = arc(cur, wR, hR, e.value(c.args[2]), e.value(c.args[3]), func(a, b, end PointF) {
				out.Segments = append(out.Segments, PathSegment{CubicTo, [3]PointF{scale(a), scale(b), scale(end)}})
			})
		case ClosePath:
			out.Segments = append(out.Segments, PathSegment{Op: ClosePath})
			cur = start
		default:
			s := PathSegment{Op: c.op}
			for i := 0; i+1 < len(c.args) && i/2 < 3; i += 2 {
				cur = PointF{e.value(c.args[i]), e.value(c.args[i+1])}
				s.Points[i/2] = scale(cur)
			}
			if c.op == MoveTo {
				start = cur
			}
			out.Segments = append(out.Segments, s)
		}
	}
	return out
}

const (
	quarterTurn = 90 * float64(Degree)
	fullTurn    = 360 * float64(Degree)
)

// arc adds the arc of an ellipse that begins at from, as cubic curves of at
// most a quarter turn, and returns where it ends. The angles are those of rays
// from the centre, not of the ellipse's parameter (20.1.9.3). A sweep of more
// than a full turn is one full turn.
func arc(from PointF, wR, hR, start, sweep float64, curve func(a, b, end PointF)) PointF {
	sweep = min(max(sweep, -fullTurn), fullTurn)
	if sweep == 0 {
		return from
	}
	parameter := func(angle float64) float64 {
		s, c := sincos(angle)
		return atan2(float64(wR*s), float64(hR*c))
	}
	t0 := parameter(start)
	d := sweep
	if math.Abs(sweep) < fullTurn {
		d = math.Mod(parameter(start+sweep)-t0, fullTurn)
		// Bring the difference to the direction of the sweep. A difference
		// next to a full turn after a small sweep is rounding.
		switch {
		case sweep > 0 && d < 0:
			d += fullTurn
		case sweep < 0 && d > 0:
			d -= fullTurn
		}
		if math.Abs(d) > fullTurn-1 && math.Abs(sweep) < fullTurn/2 {
			d = 0
		}
	}
	s, c := sincos(t0)
	cx, cy := from.X-float64(wR*c), from.Y-float64(hR*s)
	n := int(math.Ceil(math.Abs(d) / quarterTurn))
	if n == 0 {
		return from
	}
	step := d / float64(n)
	qs, qc := sincos(step / 4)
	k := float64(4 * qs / (3 * qc))
	end := from
	for i := 1; i <= n; i++ {
		s1, c1 := sincos(t0 + float64(step*float64(i)))
		p0 := end
		end = PointF{cx + float64(wR*c1), cy + float64(hR*s1)}
		a := PointF{p0.X - float64(k*float64(wR*s)), p0.Y + float64(k*float64(hR*c))}
		b := PointF{end.X + float64(k*float64(wR*s1)), end.Y - float64(k*float64(hR*c1))}
		curve(a, b, end)
		s, c = s1, c1
	}
	return end
}

// The trigonometric functions of the math package may round differently from
// one processor to another, so outlines use these: series whose products are
// all rounded before they are added.

// sincos returns the sine and cosine of an angle in 60,000ths of a degree.
func sincos(angle float64) (sin, cos float64) {
	a := math.Mod(finite(angle), fullTurn)
	quadrant := math.Floor(a/quarterTurn + 0.5)
	x := float64((a - float64(quadrant*quarterTurn)) * (math.Pi / (2 * quarterTurn))) // within ±π/4
	z := float64(x * x)
	s, c := 1.0, 1.0
	for k := 16; k >= 2; k -= 2 {
		s = 1 - float64(float64(z*s)/float64(k*(k+1)))
		c = 1 - float64(float64(z*c)/float64((k-1)*k))
	}
	s = float64(x * s)
	switch (int(quadrant)%4 + 4) % 4 {
	case 1:
		return c, -s
	case 2:
		return -s, -c
	case 3:
		return -c, s
	}
	return s, c
}

// atan2 returns the angle of the point (x, y) in 60,000ths of a degree.
func atan2(y, x float64) float64 {
	ax, ay := math.Abs(x), math.Abs(y)
	if ax == 0 && ay == 0 {
		return 0
	}
	t := min(ax, ay) / max(ax, ay)
	// Halve the angle twice, which brings t below tan(π/16).
	for range 2 {
		t = t / (1 + math.Sqrt(1+float64(t*t)))
	}
	z := float64(t * t)
	sum := 0.0
	for k := 25; k >= 1; k -= 2 {
		sum = 1/float64(k) - float64(z*sum)
	}
	a := float64(float64(4*float64(t*sum)) * (2 * quarterTurn / math.Pi))
	if ay > ax {
		a = quarterTurn - a
	}
	if x < 0 {
		a = 2*quarterTurn - a
	}
	if y < 0 {
		a = -a
	}
	return finite(a)
}
