package paint

import (
	"image/color"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onefont"
	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/layout"
)

// Block paints one block of a canvas: its fills, lines and strokes, turned and
// clipped as it says.
func (p *Painter) Block(b *layout.Block) { p.BlockRuns(b, nil) }

// BlockRuns is [Painter.Block] with each run of its lines painted as
// [Painter.LineRuns] does.
func (p *Painter) BlockRuns(b *layout.Block, around func(r *layout.Run, paint func())) {
	if p.list == nil || p.ctx.Err() != nil {
		return
	}
	m := identity
	for _, t := range b.Turns {
		m = mul(translate(Px(t.X), Px(t.Y)), turning(t.Angle), translate(-Px(t.X), -Px(t.Y)), m)
	}
	p.within(m, func() {
		draw := func() {
			p.Fills(b.Fills, false)
			for _, l := range b.Lines {
				p.LineRuns(l, around)
			}
			p.Fills(b.Fills, true)
			p.strokes(b.Strokes)
		}
		if b.Clip != nil {
			r := pxRect(*b.Clip)
			p.clipped(rectPath(r.X, r.Y, r.W, r.H), onerender.FillNonZero, draw)
			return
		}
		draw()
	})
}

func (p *Painter) strokes(strokes []layout.Stroke) {
	for _, s := range strokes {
		var q path
		q.move(Px(s.X1), Px(s.Y1))
		q.line(Px(s.X2), Px(s.Y2))
		edge := strokeOutline(polylines(q.Path), strokeButt, Px(s.Width))
		p.fillPath(edge, onerender.FillNonZero, solid(hexColor(s.Color)))
	}
}

// Fills paints the filled rectangles that go over the text, or those that go
// under it.
func (p *Painter) Fills(fills []layout.Fill, over bool) {
	if p.list == nil {
		return
	}
	// Rectangles of one colour that share an edge, as the shaded cells of a
	// table row do, are painted as one: two edges smoothed apart would let the
	// paper show between them as a hairline.
	var run layout.Fill
	flush := func() {
		if run.Color != "" {
			p.FillRect(run.Rect, run.Color)
		}
	}
	for _, f := range fills {
		if f.Over != over || f.Color == "" {
			continue
		}
		if joined, ok := join(run.Rect, f.Rect); ok && f.Color == run.Color {
			run.Rect = joined
			continue
		}
		flush()
		run = f
	}
	flush()
}

// join returns the rectangle that two make when the second continues the first
// to the right or downwards along a whole edge.
func join(a, b layout.Rect) (layout.Rect, bool) {
	switch {
	case a.Y == b.Y && a.Height == b.Height && a.X+a.Width == b.X:
		a.Width = b.X + b.Width - a.X
	case a.X == b.X && a.Width == b.Width && a.Y+a.Height == b.Y:
		a.Height = b.Y + b.Height - a.Y
	default:
		return layout.Rect{}, false
	}
	return a, true
}

// Line paints the text of a line. The fills that belong to it, such as
// underlines, are those of the block or page it is in.
func (p *Painter) Line(l *layout.Line) { p.LineRuns(l, nil) }

// LineRuns is [Painter.Line] with each run painted by a call of around, which
// may put it in an element of the structure with [Painter.Tag]; a nil around
// paints the runs as they are. The glyphs of an equation are a formula of the
// structure, described by its linear form, when the line is in an element; the
// strokes of its equations are painted with the line.
func (p *Painter) LineRuns(l *layout.Line, around func(r *layout.Run, paint func())) {
	if p.list == nil || l == nil {
		return
	}
	for i := range l.Runs {
		r := &l.Runs[i]
		if r.Kind == layout.ObjectRun {
			continue
		}
		var c color.NRGBA
		if r.Style != nil {
			c = hexColor(r.Style.Color)
		} else {
			c = color.NRGBA{A: 255}
		}
		paint := func() {
			if r.Leader != "" {
				p.leader(l, r, c)
				return
			}
			p.run(r, Px(r.X), Px(l.Baseline-r.Raise), c)
		}
		if m, ok := r.Source.(*layout.MathSource); ok && p.depth > 0 {
			glyphs := paint
			alt, ok := p.linear[m]
			if !ok {
				if p.linear == nil {
					p.linear = map[*layout.MathSource]string{}
				}
				alt = m.Linear()
				p.linear[m] = alt
			}
			paint = func() { p.Tag(onerender.TagData{Role: onerender.TagFormula, Alt: alt}, m, glyphs) }
		}
		if around != nil {
			around(r, paint)
		} else {
			paint()
		}
	}
	p.strokes(l.Strokes)
}

func (p *Painter) face(f *onefont.Face) *onerender.FontFace {
	if f == nil {
		return nil
	}
	if face, ok := p.faces[f]; ok {
		return face
	}
	face := &onerender.FontFace{Face: f}
	p.faces[f] = face
	return face
}

// run paints the glyphs of a run with its start on the baseline at x, y.
func (p *Painter) run(r *layout.Run, x, y float64, c color.NRGBA) {
	face := p.face(r.Face)
	if face == nil || len(r.Glyphs) == 0 || !(r.Size > 0) {
		return
	}
	stretch := 1.0
	if r.Style != nil && r.Style.Scale > 0 && r.Style.Scale != 100 {
		stretch = float64(r.Style.Scale) / 100
	}
	spec := onerender.GlyphRunSpec{Face: face, Size: Px(r.Size), Origin: [2]float64{x, y}, Color: rgba(c),
		Text: r.Text, RTL: r.RightToLeft}
	// The list copies what it is given, so the same room serves every run.
	spec.Glyphs, spec.X, spec.Y = p.glyphs[:0], p.xs[:0], p.ys[:0]
	for _, g := range r.Glyphs {
		spec.Glyphs = append(spec.Glyphs, uint16(g.ID))
		spec.X = append(spec.X, Px(g.X)/stretch)
		spec.Y = append(spec.Y, -Px(g.Y))
	}
	// Which characters each glyph shows is what text extraction from a written
	// file relies on, for ligatures and right-to-left text above all.
	clustered := false
	for _, g := range r.Glyphs {
		clustered = clustered || g.Cluster != 0
	}
	if clustered {
		spec.Clusters = p.clusters[:0]
		for _, g := range r.Glyphs {
			spec.Clusters = append(spec.Clusters, int32(g.Cluster))
		}
	} else if utf8.RuneCountInString(r.Text) == len(r.Glyphs) && !r.RightToLeft {
		spec.Clusters = p.clusters[:0]
		for i := range r.Text {
			spec.Clusters = append(spec.Clusters, int32(i))
		}
	}
	p.glyphs, p.xs, p.ys = spec.Glyphs, spec.X, spec.Y
	if spec.Clusters != nil {
		p.clusters = spec.Clusters
	}
	m := identity
	if stretch != 1 {
		m = mul(translate(x, 0), scaling(stretch, 1), translate(-x, 0))
	}
	p.within(m, func() { p.list.DrawGlyphRun(p.next(), spec) })
}

var leaders = map[string]string{"dot": ".", "hyphen": "-", "underscore": "_", "heavy": "_", "middleDot": "\u00b7"}

// leader fills the room of a tab with its character.
func (p *Painter) leader(l *layout.Line, r *layout.Run, c color.NRGBA) {
	mark := leaders[r.Leader]
	if mark == "" || r.Style == nil {
		return
	}
	style := *r.Style
	one := p.shape(mark, &style)
	if one == nil || one.Right <= one.X {
		return
	}
	step := one.Right - one.X
	n := int(min(r.Width/step, 2000))
	if n <= 0 {
		return
	}
	if line := p.shape(strings.Repeat(mark, n), &style); line != nil {
		for i := range line.Runs {
			p.run(&line.Runs[i], Px(r.X+line.Runs[i].X-line.X), Px(l.Baseline-r.Raise), c)
		}
	}
}

// shape sets one line of text in one style, nil when there is no font.
func (p *Painter) shape(text string, style *layout.Style) *layout.Line {
	s, err := p.setter.Shape(layout.Paragraph{Spans: []layout.Span{{Text: text, Style: style}}})
	if err != nil {
		if p.err == nil {
			p.err = err
		}
		return nil
	}
	p.substituted(s.Substitutions())
	line := s.Line(0, layout.Pt(1e8))
	return &line
}
