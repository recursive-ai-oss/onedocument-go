package paint

import (
	"cmp"
	"image/color"
	"math"
	"slices"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/drawing"
)

// area is what a fill covers: a path in the coordinates of a shape of size w by
// h, and how those lie on the page.
type area struct {
	path onerender.Path
	rule onerender.FillRule
	w, h float64
	// rotation is that of the shape, for fills that do not turn with it.
	rotation int32
	// shade changes the colours of a path that a geometry draws lighter or
	// darker; nil leaves them.
	shade func(color.NRGBA) color.NRGBA
	ctx   drawing.ColorContext
	// picture is the data of the picture that a picture fill names.
	picture []byte
	// straight is that of the shape.
	straight bool
}

func (a *area) color(c drawing.Color) (color.NRGBA, bool) {
	v, ok := c.Resolve(a.ctx)
	if ok && a.shade != nil {
		v = a.shade(v)
	}
	return v, ok
}

// pathShade is how a path's fill mode changes a colour (ECMA-376 Part 1,
// 20.1.10.37). The standard gives no amounts.
func pathShade(mode string) func(color.NRGBA) color.NRGBA {
	var keep, white float64
	switch mode {
	case "darken":
		keep = 0.6
	case "darkenLess":
		keep = 0.8
	case "lighten":
		keep, white = 0.6, 0.4
	case "lightenLess":
		keep, white = 0.8, 0.2
	default:
		return nil
	}
	return func(c color.NRGBA) color.NRGBA {
		f := func(v uint8) uint8 { return uint8(math.Round(float64(float64(v)*keep) + float64(255*white))) }
		return color.NRGBA{f(c.R), f(c.G), f(c.B), c.A}
	}
}

func (p *Painter) fill(a *area, f drawing.Fill) {
	switch f.Kind {
	case drawing.SolidFill:
		if c, ok := a.color(f.Color); ok {
			p.fillPath(a.path, a.rule, solid(c))
		}
	case drawing.GradientFill:
		if f.Gradient != nil {
			p.gradient(a, f.Gradient)
		}
	case drawing.PatternFill:
		if f.Pattern != nil {
			p.pattern(a, f.Pattern)
		}
	case drawing.PictureFill:
		if f.Picture != nil {
			p.pictureFill(a, *f.Picture)
		}
	}
}

// stops are the stops of a gradient in the order of their positions.
func (a *area) stops(g *drawing.Gradient) []onerender.GradientStop {
	list := slices.Clone(g.Stops)
	slices.SortStableFunc(list, func(x, y drawing.GradientStop) int { return cmp.Compare(x.Position, y.Position) })
	var out []onerender.GradientStop
	for _, s := range list {
		if c, ok := a.color(s.Color); ok {
			out = append(out, onerender.GradientStop{Offset: min(max(fraction(s.Position), 0), 1), Color: rgba(c)})
		}
	}
	if !a.straight && len(out) == 2 && out[0].Offset == 0 && out[1].Offset == 1 {
		return bell(out[0].Color, out[1].Color)
	}
	return out
}

// bellSteps is the straight pieces a curved blend is drawn as.
const bellSteps = 16

// bell is the blend of a gradient of one colour at its start and one at its
// end as Office draws it: mixed in linear light, the share of the second
// colour following the bell curve of a normal distribution with a standard
// deviation of a quarter of the way. The standard does not say how colours
// blend; gradients of more stops are straight from stop to stop.
func bell(from, to onerender.Color) []onerender.GradientStop {
	linear := func(v float32) float64 {
		c := float64(v)
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	encode := func(v float64) float32 {
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = float64(1.055*math.Pow(v, 1/2.4)) - 0.055
		}
		return float32(math.Round(255*min(max(v, 0), 1))) / 255
	}
	out := make([]onerender.GradientStop, bellSteps+1)
	for i := range out {
		t := float64(i) / bellSteps
		s := 0.5 + math.Erf(float64((t-0.5)*2*math.Sqrt2))/(2*math.Erf(math.Sqrt2))
		mix := func(x, y float32) float32 {
			lx := linear(x)
			return encode(lx + float64((linear(y)-lx)*s))
		}
		alpha := from.A + float32((to.A-from.A)*float32(t))
		c := onerender.Color{R: mix(from.R, to.R), G: mix(from.G, to.G), B: mix(from.B, to.B), A: alpha}
		out[i] = onerender.GradientStop{Offset: t, Color: c}
	}
	return out
}

func fraction(v drawing.Percentage) float64 { return float64(v) / float64(drawing.Percent100) }

func (p *Painter) gradientPaint(g onerender.Gradient, stops []onerender.GradientStop) (onerender.Paint, bool) {
	paint, err := p.list.AddGradient(g, stops)
	return paint, err == nil
}

// gradient paints a linear or path gradient (ECMA-376 Part 1, 20.1.8.33).
func (p *Painter) gradient(a *area, g *drawing.Gradient) {
	stops := a.stops(g)
	switch {
	case len(stops) == 0:
		return
	case len(stops) == 1:
		p.fillPath(a.path, a.rule, onerender.Paint{Kind: onerender.PaintSolid, Color: stops[0].Color})
		return
	}
	if g.Path == "" {
		if paint, ok := p.gradientPaint(a.linear(g), stops); ok {
			p.fillPath(a.path, a.rule, paint)
		}
		return
	}
	// The gradient runs from the focus rectangle, where its first stop is, out
	// to the edges.
	var l, t, r, b float64
	if v := g.FillTo.Value; g.FillTo.Set {
		l, t, r, b = fraction(v.Left), fraction(v.Top), fraction(v.Right), fraction(v.Bottom)
	}
	x0, y0 := a.w*l, a.h*t
	x1, y1 := max(x0, a.w*(1-r)), max(y0, a.h*(1-b))
	if g.Path == "circle" {
		cx, cy := (x0+x1)/2, (y0+y1)/2
		radius := math.Hypot(max(cx, a.w-cx), max(cy, a.h-cy))
		if paint, ok := p.gradientPaint(onerender.Gradient{Kind: onerender.PaintRadial,
			From: [2]float64{cx, cy}, To: [2]float64{radius, radius}}, stops); ok {
			p.fillPath(a.path, a.rule, paint)
		}
		return
	}
	// Rectangular: one linear gradient for each side, in the quadrilateral
	// between the side of the focus and the side of the box. The left and right
	// ones reach under the other two, so that no paper shows along the joins.
	p.clipped(a.path, a.rule, func() {
		side := func(from, to [2]float64, corners ...float64) {
			if from == to {
				return
			}
			var q path
			q.move(corners[0], corners[1])
			for i := 2; i < len(corners); i += 2 {
				q.line(corners[i], corners[i+1])
			}
			q.close()
			if paint, ok := p.gradientPaint(onerender.Gradient{Kind: onerender.PaintLinear, From: from, To: to}, stops); ok {
				p.fillPath(q.Path, onerender.FillNonZero, paint)
			}
		}
		side([2]float64{x0, 0}, [2]float64{0, 0}, 0, 0, x1, 0, x1, a.h, 0, a.h)
		side([2]float64{x1, 0}, [2]float64{a.w, 0}, x0, 0, a.w, 0, a.w, a.h, x0, a.h)
		side([2]float64{0, y0}, [2]float64{0, 0}, 0, 0, x0, y0, x1, y0, a.w, 0)
		side([2]float64{0, y1}, [2]float64{0, a.h}, 0, a.h, x0, y1, x1, y1, a.w, a.h)
		p.fillPath(rectPath(x0, y0, x1-x0, y1-y0), onerender.FillNonZero,
			onerender.Paint{Kind: onerender.PaintSolid, Color: stops[0].Color})
	})
}

// linear is the gradient line in the shape's coordinates. A scaled angle is
// one of the unit square that is stretched to the shape.
func (a *area) linear(g *drawing.Gradient) onerender.Gradient {
	turn := float64(g.Angle) / 60000 * math.Pi / 180
	sin, cos := math.Sincos(turn)
	w, h := max(a.w, 1e-3), max(a.h, 1e-3)
	fixed := g.Rotate.Set && !g.Rotate.Value && a.rotation != 0
	if fixed {
		// The angle is the page's: take the shape's turn off it.
		sin, cos = math.Sincos(turn - float64(a.rotation)/60000*math.Pi/180)
	}
	// (nx, ny) is how fast the position in the gradient grows across the box.
	var nx, ny float64
	if g.Scaled.Value {
		k := math.Abs(cos) + math.Abs(sin)
		nx, ny = cos/(w*k), sin/(h*k)
	} else {
		k := float64(w*math.Abs(cos)) + float64(h*math.Abs(sin))
		nx, ny = cos/k, sin/k
	}
	n := float64(nx*nx) + float64(ny*ny)
	if !(n > 0) {
		return onerender.Gradient{Kind: onerender.PaintLinear}
	}
	dx, dy := nx/(2*n), ny/(2*n)
	return onerender.Gradient{Kind: onerender.PaintLinear,
		From: [2]float64{w/2 - dx, h/2 - dy}, To: [2]float64{w/2 + dx, h/2 + dy}}
}
