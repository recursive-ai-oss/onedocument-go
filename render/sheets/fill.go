package sheets

import (
	"math"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/paint"
	"recursiveai.org/go/onedocument/layout"
	sheetlayout "recursiveai.org/go/onedocument/layout/sheets"
)

// maxStops bounds the colours of one cell's gradient.
const maxStops = 64

// shading paints a cell's pattern or gradient (ECMA-376 Part 1, 18.8).
func (b *builder) shading(block *layout.Block, src *sheetlayout.Shading) {
	if len(block.Fills) == 0 {
		return
	}
	shown := block.Fills[0].Rect
	if src.Gradient == nil {
		// A name that is no pattern is painted in the colour that stands for it.
		if !b.p.SheetPattern(shown, src.Pattern, src.Foreground, src.Background) {
			b.p.Block(block)
		}
		return
	}
	g := cellGradient(src)
	if len(g.Stops) == 0 {
		b.p.Block(block)
		return
	}
	shape := paint.Shape{Box: src.Box, Straight: true, Fill: drawing.Fill{Kind: drawing.GradientFill, Gradient: g}}
	b.p.Clip(shown, func() { b.p.Shape(shape) })
}

// cellGradient is the gradient of a cell as DrawingML would have it (ECMA-376
// Part 1, 18.8.24). The angle of a linear one is stretched with the cell, so
// that at 45 degrees the lines of one colour run from corner to corner. A path
// gradient starts at the rectangle whose edges are the given fractions of the
// way across and down the cell, and runs out to the edges of the cell.
func cellGradient(src *sheetlayout.Shading) *drawing.Gradient {
	in := src.Gradient
	// part is a fraction of the file as a percentage, between none and all.
	part := func(v float64) drawing.Percentage {
		if !(v > 0) {
			return 0
		}
		return drawing.Percentage(math.Round(min(v, 1) * float64(drawing.Percent100)))
	}
	out := &drawing.Gradient{}
	if in.Type == "path" {
		out.Path = "rect"
		out.FillTo = drawing.Set(drawing.RelativeRect{Left: part(in.Left), Top: part(in.Top),
			Right: drawing.Percent100 - part(in.Right), Bottom: drawing.Percent100 - part(in.Bottom)})
	} else {
		degree := math.Mod(in.Degree, 360)
		if math.IsNaN(degree) {
			degree = 0
		}
		if degree < 0 {
			degree += 360
		}
		out.Linear, out.Angle, out.Scaled = true, drawing.Angle(math.Round(degree*60000)), drawing.Set(true)
	}
	for i, stop := range in.Stops {
		if i >= len(src.Colors) || len(out.Stops) == maxStops {
			break
		}
		if c, ok := drawing.ParseRGB(src.Colors[i]); ok {
			out.Stops = append(out.Stops, drawing.GradientStop{Position: part(stop.Position), Color: drawing.SRGB(c)})
		}
	}
	return out
}
