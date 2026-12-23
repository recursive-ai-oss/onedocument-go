package paint

import (
	"image/color"
	"math"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
)

// Shape is a DrawingML shape or picture at its place on the page.
type Shape struct {
	// Box is where the shape is before it is turned about its centre.
	Box layout.Rect
	// Rotation is clockwise, in 60000ths of a degree, and comes after the
	// flips.
	Rotation     int32
	FlipH, FlipV bool
	// Geometry is an a:prstGeom or a:custGeom; the zero node is a rectangle.
	Geometry markup.Node
	// Fill, Line and Effects have absolute colours, or colours that Colors
	// resolves. A fill of an unset kind paints nothing.
	Fill    drawing.Fill
	Line    drawing.Line
	Effects drawing.Effects
	// FillData is the picture file that a picture fill names.
	FillData []byte
	// Picture is drawn over the fill and under the line, clipped to the
	// geometry.
	Picture *Picture
	Colors  drawing.ColorContext
	// Straight blends a gradient of two colours from the one to the other in
	// a straight line, as fills that are not DrawingML do.
	Straight bool

	// preset, with its adjustments, or course takes the place of Geometry
	// for shapes that are not read from markup.
	preset *drawing.Geometry
	adjust []drawing.Guide
	course onerender.Path
}

type outline struct {
	path   onerender.Path
	fill   string
	stroke bool
}

// outlines evaluates the geometry at the size of the box, in pixels.
func (p *Painter) outlines(s *Shape, w, h float64) []outline {
	if len(s.course.Verbs) > 0 {
		return []outline{{path: s.course, fill: "none", stroke: true}}
	}
	if !s.Geometry.IsZero() || s.preset != nil {
		g, adjust, err := s.preset, s.adjust, error(nil)
		if g == nil {
			g, adjust, err = drawing.GeometryOf(s.Geometry, p.cfg.Limits)
		}
		if err == nil && g != nil {
			var out []outline
			for _, q := range g.Evaluate(drawing.EMU(s.Box.Width/10), drawing.EMU(s.Box.Height/10), adjust).Paths {
				var b path
				for _, seg := range q.Segments {
					var c [6]float64
					for i, pt := range seg.Points {
						c[2*i], c[2*i+1] = pt.X*pxPerEMU, pt.Y*pxPerEMU
					}
					switch seg.Op {
					case drawing.MoveTo:
						b.move(c[0], c[1])
					case drawing.LineTo:
						b.line(c[0], c[1])
					case drawing.QuadTo:
						b.quad(c[0], c[1], c[2], c[3])
					case drawing.CubicTo:
						b.cubic(c[0], c[1], c[2], c[3], c[4], c[5])
					case drawing.ClosePath:
						b.close()
					}
				}
				if len(b.Verbs) > 0 && b.Verbs[0] == onerender.VerbMove {
					out = append(out, outline{b.Path, q.Fill, q.Stroke})
				}
			}
			return out
		}
		p.Report(ContentSkipped)
	}
	return []outline{{path: rectPath(0, 0, w, h), stroke: true}}
}

// Shape paints a shape: its effects, fill, picture and line.
func (p *Painter) Shape(s Shape) {
	if p.list == nil || p.ctx.Err() != nil {
		return
	}
	w, h := max(0, Px(s.Box.Width)), max(0, Px(s.Box.Height))
	paths := p.outlines(&s, w, h)
	m := mul(translate(Px(s.Box.X)+w/2, Px(s.Box.Y)+h/2), turning(s.Rotation), scaling(sign(s.FlipH), sign(s.FlipV)), translate(-w/2, -h/2))

	var filled, stroked []onerender.Path
	var all path
	for _, o := range paths {
		if o.fill != "none" {
			filled = append(filled, o.path)
			all.append(o.path)
		}
		if o.stroke {
			stroked = append(stroked, o.path)
		}
	}
	shows := s.Fill.Kind != drawing.FillUnset && s.Fill.Kind != drawing.NoFill && s.Fill.Kind != drawing.GroupFill || s.Picture != nil
	width := lineWidth(s.Line)
	var line onerender.Path
	if visible(s.Line.Fill) && len(stroked) > 0 {
		l, lw := s.Line, width
		if l.Align.Value == "in" {
			lw *= 2
		}
		line = lineArea(stroked, l, lw)
	}
	base := area{rule: onerender.FillEvenOdd, w: w, h: h, rotation: s.Rotation, ctx: s.Colors, straight: s.Straight}

	// body paints the fill, the picture and the line in the shape's
	// coordinates.
	body := func() {
		for _, o := range paths {
			if o.fill == "none" {
				continue
			}
			a := base
			a.path, a.shade, a.picture = o.path, pathShade(o.fill), s.FillData
			p.fill(&a, s.Fill)
		}
		if s.Picture != nil && len(filled) > 0 {
			a := base
			a.path, a.picture = all.Path, s.Picture.Data
			if s.Picture.Blip.Tile != nil {
				p.tiled(&a, s.Picture.Blip)
			} else {
				p.stretched(&a, s.Picture)
			}
		}
		if len(line.Verbs) > 0 {
			a := base
			a.path, a.rule = line, onerender.FillNonZero
			if s.Line.Align.Value == "in" && len(filled) > 0 {
				p.clipped(all.Path, onerender.FillEvenOdd, func() { p.fill(&a, s.Line.Fill) })
			} else {
				p.fill(&a, s.Line.Fill)
			}
		}
	}
	p.effects(&s, m, &silhouette{fill: all.Path, line: line, filled: shows && len(filled) > 0, w: w, h: h}, body)
}

func sign(flip bool) float64 {
	if flip {
		return -1
	}
	return 1
}

// silhouette is the outline of what a shape covers, which its effects are made
// of.
type silhouette struct {
	fill, line onerender.Path
	filled     bool
	w, h       float64
}

func (p *Painter) paintSilhouette(s *silhouette, c color.NRGBA) {
	if s.filled {
		p.fillPath(s.fill, onerender.FillEvenOdd, solid(c))
	}
	p.fillPath(s.line, onerender.FillNonZero, solid(c))
}

// translucent runs paint, which uses the opaque colour it is given, at the
// opacity of the colour, so that what overlaps in it does not add up.
func (p *Painter) translucent(c color.NRGBA, paint func(opaque color.NRGBA)) {
	if c.A == 255 {
		paint(c)
		return
	}
	p.list.PushGroup(p.next(), float64(c.A)/255, onerender.BlendNormal)
	c.A = 255
	paint(c)
	p.list.PopGroup()
}

func blur(deviation float64) []onerender.FilterOp {
	if !(deviation > 0.01) {
		return nil
	}
	return []onerender.FilterOp{{Kind: onerender.FilterBlur, A: min(deviation, 200)}}
}

func emuPx(v drawing.EMU) float64 { return max(-1e5, min(float64(v)*pxPerEMU, 1e5)) }

// direction is the offset of a distance in a direction.
func direction(distance drawing.EMU, angle drawing.Angle) (float64, float64) {
	sin, cos := math.Sincos(float64(angle) / 60000 * math.Pi / 180)
	return emuPx(distance) * cos, emuPx(distance) * sin
}

// anchored is the scale and skew of a shadow or reflection, which leave the
// named point of the box in place.
func anchored(align string, w, h float64, sx, sy drawing.Percentage, kx, ky drawing.Angle) matrix {
	if sx == 0 {
		sx = drawing.Percent100
	}
	if sy == 0 {
		sy = drawing.Percent100
	}
	x, y := w/2, h
	switch align {
	case "tl", "l", "bl":
		x = 0
	case "tr", "r", "br":
		x = w
	}
	switch align {
	case "tl", "t", "tr":
		y = 0
	case "l", "ctr", "r":
		y = h / 2
	}
	tan := func(a drawing.Angle) float64 {
		return max(-10, min(math.Tan(float64(a)/60000*math.Pi/180), 10))
	}
	return mul(translate(x, y), matrix{fraction(sx), tan(ky), tan(kx), fraction(sy), 0, 0}, translate(-x, -y))
}

// effects paints a shape with its effects (ECMA-376 Part 1, 20.1.8).
func (p *Painter) effects(s *Shape, m matrix, sil *silhouette, body func()) {
	e := s.Effects
	resolve := func(c drawing.Color) (color.NRGBA, bool) { return c.Resolve(s.Colors) }
	shadow := func(sh *drawing.Shadow) {
		if sh == nil {
			return
		}
		c, ok := resolve(sh.Color)
		if !ok {
			return
		}
		dx, dy := direction(sh.Distance, sh.Direction)
		align := sh.Align
		if align == "" {
			align = "b"
		}
		scale := anchored(align, sil.w, sil.h, sh.ScaleX, sh.ScaleY, sh.SkewX, sh.SkewY)
		at := mul(translate(dx, dy), m, scale)
		if sh.Rotate {
			at = mul(m, translate(dx, dy), scale)
		}
		p.within(at, func() {
			p.filtered(blur(emuPx(sh.Blur)/2), func() {
				p.translucent(c, func(c color.NRGBA) { p.paintSilhouette(sil, c) })
			})
		})
	}
	content := func() {
		soft := 0.0
		if e.SoftEdge.Set && sil.filled {
			soft = emuPx(e.SoftEdge.Value)
		}
		if soft > 0 {
			p.softEdged(sil, soft, body)
		} else {
			body()
		}
		if sh := e.InnerShadow; sh != nil && sil.filled {
			if c, ok := resolve(sh.Color); ok {
				dx, dy := direction(sh.Distance, sh.Direction)
				reach := emuPx(sh.Blur) + math.Hypot(dx, dy) + 10
				var ring path
				ring.rect(-reach, -reach, sil.w+2*reach, sil.h+2*reach)
				hole := len(ring.Coords)
				ring.append(sil.fill)
				for i := hole; i+1 < len(ring.Coords); i += 2 {
					ring.Coords[i] += dx
					ring.Coords[i+1] += dy
				}
				p.clipped(sil.fill, onerender.FillEvenOdd, func() {
					p.filtered(blur(emuPx(sh.Blur)/2), func() {
						p.translucent(c, func(c color.NRGBA) { p.fillPath(ring.Path, onerender.FillEvenOdd, solid(c)) })
					})
				})
			}
		}
	}
	shadow(e.OuterShadow)
	shadow(e.PresetShadow)
	if g := e.Glow; g != nil {
		if c, ok := resolve(g.Color); ok && emuPx(g.Radius) > 0 {
			radius := emuPx(g.Radius)
			var edge onerender.Path
			if sil.filled {
				edge = strokeOutline(polylines(sil.fill), drawing.Line{}, 2*radius)
			}
			var around onerender.Path
			if len(sil.line.Verbs) > 0 {
				around = strokeOutline(polylines(sil.line), drawing.Line{}, 2*radius)
			}
			p.within(m, func() {
				p.filtered(blur(radius/4), func() {
					p.translucent(c, func(c color.NRGBA) {
						p.paintSilhouette(sil, c)
						p.fillPath(edge, onerender.FillNonZero, solid(c))
						p.fillPath(around, onerender.FillNonZero, solid(c))
					})
				})
			})
		}
	}
	if r := e.Reflection; r != nil {
		p.reflection(r, m, sil, content)
	}
	var whole []onerender.FilterOp
	if e.Blur != nil {
		whole = blur(emuPx(e.Blur.Radius) / 2)
	}
	p.within(m, func() { p.filtered(whole, content) })
}

// softEdged fades what body paints towards the edge of the shape.
func (p *Painter) softEdged(sil *silhouette, radius float64, body func()) {
	inner := sil.fill
	if q, ok := curves(sil.fill); ok {
		if shrunk, err := q.Offset(-radius/2, 0); err == nil {
			if flat, err := shrunk.Flatten(flatness); err == nil {
				inner = polygons(flat)
			}
		}
	}
	p.clipped(sil.fill, onerender.FillEvenOdd, func() {
		p.list.PushMask(p.next())
		p.list.PushMaskLayer(p.next(), onerender.MaskAlpha, onerender.MaskCompositeAdd)
		p.filtered(blur(radius/4), func() { p.fillPath(inner, onerender.FillEvenOdd, solid(color.NRGBA{A: 255})) })
		p.list.PopMaskLayer()
		body()
		p.list.PopMask()
	})
}

// reflection paints the mirror image under a shape, fading with its distance.
func (p *Painter) reflection(r *drawing.Reflection, m matrix, sil *silhouette, content func()) {
	align := r.Align
	if align == "" {
		align = "b"
	}
	dx, dy := direction(r.Distance, r.Direction)
	mirror := mul(translate(dx, dy), anchored(align, sil.w, sil.h, r.ScaleX, r.ScaleY, r.SkewX, r.SkewY))
	top := sil.h + dy
	p.within(m, func() {
		fade, ok := p.gradientPaint(onerender.Gradient{Kind: onerender.PaintLinear, From: [2]float64{0, top}, To: [2]float64{0, top + sil.h}},
			[]onerender.GradientStop{
				{Offset: fraction(r.StartPosition), Color: onerender.Color{A: float32(fraction(r.StartAlpha))}},
				{Offset: fraction(r.EndPosition), Color: onerender.Color{A: float32(fraction(r.EndAlpha))}},
			})
		if !ok {
			return
		}
		p.list.PushMask(p.next())
		p.list.PushMaskLayer(p.next(), onerender.MaskAlpha, onerender.MaskCompositeAdd)
		p.fillPath(rectPath(-sil.w, top, 3*sil.w, sil.h), onerender.FillNonZero, fade)
		p.list.PopMaskLayer()
		p.filtered(blur(emuPx(r.Blur)/2), func() { p.within(mirror, content) })
		p.list.PopMask()
	})
}
