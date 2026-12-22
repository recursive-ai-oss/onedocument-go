// Package slides paints the slides of a presentation.
package slides

import (
	"context"
	"errors"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/layout"
	slidelayout "recursiveai.org/go/onedocument/layout/slides"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/render"
)

// Paint paints one page for each slide of p that is shown, at the size of the
// slide: the background, the shapes of the master and layout, then the
// slide's own. The presentation is not changed, and must not be while Paint
// runs. It fails with [diag.ErrUnsupported] when there is text and no font to
// draw it with.
//
// [diag.ErrUnsupported]: recursiveai.org/go/onedocument/diag.ErrUnsupported
func Paint(p *presentation.Presentation, options ...render.Option) (*render.Document, error) {
	return PaintContext(context.Background(), p, options...)
}

// PaintContext is [Paint], stopping with the context's error when the context
// ends.
func PaintContext(ctx context.Context, p *presentation.Presentation, options ...render.Option) (*render.Document, error) {
	if p == nil {
		return nil, errors.New("slides: nil presentation")
	}
	c := render.NewConfig(options...)
	settings := []slidelayout.Option{slidelayout.WithFonts(c.Fonts), slidelayout.WithMaxPages(c.MaxPages)}
	if c.Hidden {
		settings = append(settings, slidelayout.WithHiddenSlides())
	}
	laid, err := slidelayout.LayoutContext(ctx, p, settings...)
	if err != nil {
		return nil, err
	}
	b := &builder{p: render.NewPainter(ctx, options...), charts: render.Charts(p.Package())}
	for _, page := range laid.Pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b.page(page)
	}
	return b.p.Finish()
}

type builder struct {
	p      *render.Painter
	charts render.ChartLookup
	res    *presentation.Resolution
}

func (b *builder) page(page *layout.Canvas) {
	b.p.AddPage(page.Width, page.Height)
	slide, ok := page.Source.(*presentation.Slide)
	if !ok {
		return
	}
	b.res = slide.Resolve()
	b.background(page)
	for _, block := range page.Blocks {
		switch src := block.Source.(type) {
		case *presentation.Slide:
			// The background is painted whole above.
			continue
		case *slidelayout.Object:
			if len(block.Lines) == 0 && len(block.Fills) == 0 && len(block.Strokes) == 0 {
				b.object(src)
				continue
			}
		case *slidelayout.Cell:
			if len(block.Lines) == 0 && (len(block.Fills) == 0 || block.Fills[0].Rect == src.Box) {
				fill := src.Style.Fill.Resolve(b.colors())
				if fill.Kind == drawing.PictureFill {
					b.p.Report(render.ContentSkipped)
				}
				b.p.Shape(render.Shape{Box: src.Box, Fill: fill, Colors: b.colors()})
				continue
			}
		}
		b.p.Block(block)
	}
}

func (b *builder) colors() drawing.ColorContext { return b.res.Drawing().Colors(drawing.Color{}) }

func (b *builder) background(page *layout.Canvas) {
	fill, _ := b.res.Background()
	if fill.Kind == drawing.FillUnset || fill.Kind == drawing.NoFill {
		return
	}
	s := render.Shape{Box: layout.Rect{Width: page.Width, Height: page.Height}, Fill: fill.Resolve(b.colors()), Colors: b.colors()}
	if part := b.res.BackgroundPicture(); part != nil {
		s.FillData, _ = part.Data()
	}
	b.p.Shape(s)
}

const nsP = "http://schemas.openxmlformats.org/presentationml/2006/main"

// object paints a shape as it looks on the slide, without its text.
func (b *builder) object(obj *slidelayout.Object) {
	s := obj.Shape
	part := s.Surface().Part()
	switch s.Kind() {
	case presentation.KindTable:
		return
	case presentation.KindChart:
		if ref, id := find(s.Node(), "chart", "id"); !ref.IsZero() {
			if c := b.charts(part, id); c != nil {
				b.p.Chart(obj.Box, c)
				return
			}
		}
		b.p.Report(render.ContentSkipped)
		return
	case presentation.KindOLEObject, presentation.KindGraphicFrame:
		// An embedded object shows the picture that was saved with it.
		if _, id := find(s.Node(), "blip", "embed"); id != "" {
			if pic := render.PartPicture(render.Related(part, id), nil); pic != nil {
				b.p.Shape(render.Shape{Box: obj.Box, Rotation: obj.Rotation, FlipH: obj.FlipH, FlipV: obj.FlipV, Picture: pic})
				return
			}
		}
		b.p.Report(render.ContentSkipped)
		return
	case presentation.KindDiagram, presentation.KindContentPart:
		b.p.Report(render.ContentSkipped)
		return
	}
	look := obj.Look
	shape := render.Shape{Box: obj.Box, Rotation: obj.Rotation, FlipH: obj.FlipH, FlipV: obj.FlipV,
		Geometry: look.Geometry, Fill: look.Fill, Line: look.Line, Effects: look.Effects, Colors: b.colors()}
	if shape.Fill.Kind == drawing.GroupFill {
		// No group around the shape has a fill.
		shape.Fill = drawing.Fill{Kind: drawing.NoFill}
	} else if shape.Fill.Kind == drawing.PictureFill {
		if img := b.res.FillPicture(s); img != nil {
			shape.FillData, _ = img.Data()
		}
	}
	if blip := s.Node().Child(nsP, "blipFill"); !blip.IsZero() {
		fill := drawing.ParseFill(blip).Resolve(shape.Colors)
		if img := s.Picture(); img != nil {
			shape.Picture = render.PartPicture(img, fill.Picture)
		} else {
			b.p.Report(render.PictureMissing)
		}
	}
	b.p.Shape(shape)
}

// find returns the first element below n with the local name and a
// relationship attribute, and the id the attribute holds.
func find(n markup.Node, local, name string) (markup.Node, string) {
	for e := range n.Descendants() {
		if e.LocalName() != local {
			continue
		}
		for _, space := range []string{"http://schemas.openxmlformats.org/officeDocument/2006/relationships",
			"http://purl.oclc.org/ooxml/officeDocument/relationships"} {
			if id, ok := e.Attr(space, name); ok {
				return e, id
			}
		}
	}
	return markup.Node{}, ""
}
