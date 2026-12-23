package slides

import (
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/smartart"
)

// diagram puts the shapes of a SmartArt diagram on the page: those of its
// stored drawing, or its layout run when that is missing or out of date. A
// diagram that cannot be read is noted and left out.
func (b *builder) diagram(page *layout.Canvas, obj *Object) error {
	frame, ok := smartart.FrameOf(b.p.Package(), obj.Shape.Surface().Part(), obj.Shape.Node())
	if !ok {
		b.note("layout.smartart")
		return nil
	}
	options := []smartart.Option{smartart.WithFonts(b.fonts), smartart.WithColors(b.hex),
		smartart.WithOrigin(obj.Box.X, obj.Box.Y), smartart.WithRegeneration(b.config.diagrams)}
	if l := b.current.Layout(); l != nil && l.Master() != nil {
		if theme, err := l.Master().Theme(); err == nil && theme != nil {
			options = append(options, smartart.WithFontScheme(theme.Styles().Fonts))
		}
	}
	d, err := frame.Diagram()
	if err == nil {
		var result *smartart.Result
		if result, err = d.ShapesContext(b.ctx, obj.Box.Width, obj.Box.Height, options...); err == nil {
			obj.Diagram = result
			for _, s := range result.Substitutions {
				if _, ok := b.subs[s.Requested]; !ok {
					b.subs[s.Requested] = s
				}
			}
			if result.Source == smartart.NoSource {
				b.note("layout.smartart")
			}
			page.Blocks = append(page.Blocks, result.Blocks()...)
			return nil
		}
	}
	if ctxErr := b.ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	b.note("layout.smartart")
	return nil
}
