package sheets

import (
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/paint"
	"recursiveai.org/go/onedocument/layout"
	sheetlayout "recursiveai.org/go/onedocument/layout/sheets"
)

// gradientBar paints a data bar whose colour fades towards its end, away from
// the axis. The first fill of the block is the bar, the rest its outline.
func (b *builder) gradientBar(block *layout.Block, src *sheetlayout.DataBar) {
	bar := block.Fills[0]
	color, ok := drawing.ParseRGB(bar.Color)
	if !ok {
		b.p.Block(block)
		return
	}
	// The far end keeps a tint of the colour, so that the length shows.
	pale := func(v uint8) uint8 { return uint8(255 - (255-int(v))/10) }
	from, to := drawing.SRGB(color), drawing.SRGB(drawing.RGB{R: pale(color.R), G: pale(color.G), B: pale(color.B)})
	if src.Bar.Negative {
		from, to = to, from
	}
	shape := paint.Shape{Box: bar.Rect, Straight: true, Fill: drawing.Fill{Kind: drawing.GradientFill, Gradient: &drawing.Gradient{
		Linear: true, Stops: []drawing.GradientStop{{Position: 0, Color: from}, {Position: drawing.Percent100, Color: to}}}}}
	paint := func() {
		b.p.Shape(shape)
		rest := *block
		rest.Fills, rest.Clip = block.Fills[1:], nil
		b.p.Block(&rest)
	}
	if block.Clip != nil {
		b.p.Clip(*block.Clip, paint)
		return
	}
	paint()
}
