package paint

import (
	"math"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/layout"
)

// Chart paints a chart in a box, laid out at the size of the box.
func (p *Painter) Chart(box layout.Rect, c *chart.Chart) {
	if p.list == nil || c == nil || box.Width <= 0 || box.Height <= 0 {
		return
	}
	d := c.Layout(box.Width, box.Height, chart.WithFonts(p.cfg.Fonts))
	p.substituted(d.Substitutions)
	if d == nil {
		return
	}
	// The drawing is in points.
	const k = 4.0 / 3
	p.within(mul(translate(Px(box.X), Px(box.Y)), scaling(k, k)), func() {
		p.clipped(rectPath(0, 0, box.Width.Points(), box.Height.Points()), onerender.FillNonZero, func() {
			for i := range d.Items {
				if p.ctx.Err() != nil {
					return
				}
				p.chartItem(&d.Items[i])
			}
		})
	})
}

func (p *Painter) chartItem(it *chart.Item) {
	if it.Text != nil {
		p.chartText(it.Text)
		return
	}
	var b path
	for _, s := range it.Path {
		switch s.Kind {
		case chart.MoveTo:
			b.move(s.P[0].X, s.P[0].Y)
		case chart.LineTo:
			b.line(s.P[0].X, s.P[0].Y)
		case chart.CubicTo:
			b.cubic(s.P[0].X, s.P[0].Y, s.P[1].X, s.P[1].Y, s.P[2].X, s.P[2].Y)
		case chart.ClosePath:
			b.close()
		}
	}
	if len(b.Verbs) == 0 || b.Verbs[0] != onerender.VerbMove {
		return
	}
	if f := it.Fill; f != nil {
		paint, ok := solid(f.Color), true
		if g := f.Gradient; g != nil && len(g.Stops) > 0 {
			var stops []onerender.GradientStop
			for _, s := range g.Stops {
				stops = append(stops, onerender.GradientStop{Offset: s.Position, Color: rgba(s.Color)})
			}
			r := b.Path.Bounds()
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			shade := onerender.Gradient{Kind: onerender.PaintRadial, From: [2]float64{cx, cy},
				To: [2]float64{math.Hypot(r.W, r.H) / 2, math.Hypot(r.W, r.H) / 2}}
			if !g.Radial {
				sin, cos := math.Sincos(g.Angle * math.Pi / 180)
				half := (float64(r.W*math.Abs(cos)) + float64(r.H*math.Abs(sin))) / 2
				shade = onerender.Gradient{Kind: onerender.PaintLinear,
					From: [2]float64{cx - cos*half, cy - sin*half}, To: [2]float64{cx + cos*half, cy + sin*half}}
			}
			paint, ok = p.gradientPaint(shade, stops)
		}
		if ok {
			p.fillPath(b.Path, onerender.FillNonZero, paint)
		}
	}
	if s := it.Stroke; s != nil && s.Width > 0 {
		lines := polylines(b.Path)
		var edge onerender.Path
		if len(s.Dash) > 0 {
			edge = dashedOutline(lines, s.Width, s.Dash)
		} else {
			edge = strokeOutline(lines, strokeButt, s.Width)
		}
		p.fillPath(edge, onerender.FillNonZero, solid(s.Color))
	}
}

func (p *Painter) chartText(t *chart.Text) {
	if t.Text == "" || !(t.Size > 0) {
		return
	}
	line := p.shape(t.Text, &layout.Style{Font: t.Family, Size: layout.Pt(t.Size), Bold: t.Bold, Italic: t.Italic})
	if line == nil {
		return
	}
	// The runs are in CSS pixels; take them back to the points of the drawing.
	const k = 3.0 / 4
	m := mul(translate(t.X, t.Y), turning(int32(math.Round(math.Mod(t.Rotation, 360)*60000))), scaling(k, k))
	p.within(m, func() {
		for i := range line.Runs {
			p.run(&line.Runs[i], Px(line.Runs[i].X-line.X), 0, t.Color)
		}
	})
}
