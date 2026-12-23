package paint

import (
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/smartart"
)

// Diagram paints the geometry of one shape of a SmartArt diagram, with the
// colours and theme line styles of r; a nil r is an empty theme. The text of
// the shape is painted by [Painter.DiagramText].
func (p *Painter) Diagram(s *smartart.Shape, r *drawing.Resolver) {
	if p.list == nil || s == nil || s.Geometry == "" {
		return
	}
	if r == nil {
		r = &drawing.Resolver{}
	}
	out := Shape{Box: s.Box, Rotation: s.Rotation, FlipH: s.FlipH, FlipV: s.FlipV, Colors: r.Colors(drawing.Color{})}
	if s.Fill.Color.IsSet() {
		out.Fill = drawing.Solid(s.Fill.Color).Resolve(out.Colors)
	}
	var line drawing.Line
	if ref := s.Style.Line; ref.Set && ref.Value.Index > 0 && r.Theme != nil {
		line = r.Theme.Format.Line(ref.Value.Index).Resolve(r.Colors(ref.Value.Color))
	}
	if s.Line.Color.IsSet() {
		line.Fill = drawing.Solid(s.Line.Color).Resolve(out.Colors)
	}
	if s.LineWidth > 0 {
		line.Width = drawing.Set(drawing.EMU(s.LineWidth / 10))
	}
	if s.HeadArrow {
		line.Head.Type = drawing.Set("triangle")
	}
	if s.TailArrow {
		line.Tail.Type = drawing.Set("triangle")
	}
	out.Line = line
	switch g, ok := drawing.LookupPreset(s.Geometry); {
	case ok:
		out.preset, out.adjust = g, s.Adjust
	case s.Geometry == "custom" && len(s.Path) > 1:
		// The course is in page coordinates, the outline in the box's.
		var course path
		for i, pt := range s.Path {
			x, y := Px(pt.X-s.Box.X), Px(pt.Y-s.Box.Y)
			if i == 0 {
				course.move(x, y)
			} else {
				course.line(x, y)
			}
		}
		out.course = course.Path
	default:
		p.Report(ContentSkipped)
		return
	}
	p.Shape(out)
}

// DiagramText paints the lines of the text of a diagram shape, with what their
// styles paint.
func (p *Painter) DiagramText(lines []*layout.Line) {
	for _, l := range lines {
		// The lines are the caller's: decorating one sets its strokes.
		one := l.Clone()
		fills := one.Decorate()
		p.Fills(fills, false)
		p.Line(one)
		p.Fills(fills, true)
	}
}

// smartArt lays out and paints the diagram that a dgm:relIds names, in the box
// of its frame. It reports false when there is none to paint.
func (p *Painter) smartArt(o *Objects, relIDs markup.Node, box layout.Rect) bool {
	frame, ok := smartart.FrameOf(o.Package, o.Part, relIDs.Parent())
	if !ok {
		return false
	}
	r := o.Drawing
	if r == nil {
		r = &drawing.Resolver{}
	}
	options := []smartart.Option{smartart.WithFonts(p.cfg.Fonts), smartart.WithOrigin(box.X, box.Y),
		smartart.WithRegeneration(p.cfg.Diagrams),
		smartart.WithColors(func(c drawing.Color) string { return hexOf(c, r.Colors(drawing.Color{})) })}
	if r.Theme != nil {
		options = append(options, smartart.WithFontScheme(r.Theme.Fonts))
	}
	var result *smartart.Result
	if diagram, err := frame.Diagram(); err == nil {
		result, _ = diagram.ShapesContext(p.ctx, box.Width, box.Height, options...)
	}
	p.ReportDiagram(relIDs.Parent(), result)
	if result == nil || result.Source == smartart.NoSource {
		return false
	}
	p.substituted(result.Substitutions)
	for _, s := range result.Shapes {
		p.Diagram(s, r)
		p.DiagramText(s.Lines)
	}
	return true
}
