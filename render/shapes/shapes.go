// Package shapes paints one DrawingML object by itself: a shape, picture,
// group, chart or SmartArt diagram of a file, at a size of the caller's
// choosing. The packages that paint whole documents do not need it.
//
//	object, err := markup.Parse([]byte(`<p:sp xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">` +
//		`<p:spPr><a:prstGeom prst="ellipse"/><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill></p:spPr></p:sp>`))
//	if err != nil {
//		return err
//	}
//	result, err := shapes.Paint(shapes.Source{}, object.Root(), layout.Pt(100), layout.Pt(50))
//	if err != nil {
//		return err
//	}
//	if err := result.WritePNG(os.Stdout, 0, 96); err != nil {
//		return err
//	}
package shapes

import (
	"context"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/paint"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/render"
)

// Source is where an object finds what it refers to. The zero value serves a
// shape that refers to nothing and takes no colour from a theme.
type Source struct {
	// Package holds Part. Without it charts and diagrams are left out.
	Package *opc.Package
	// Part holds the object; its relationships name pictures, charts and
	// diagrams.
	Part *opc.Part
	// Theme resolves theme colours and styles; nil has none.
	Theme *drawing.Resolver
}

// Paint paints an object on a page of the given size, which it fills: the size
// stands for the object's own, and its rotation and flips stay. The object is
// a w:drawing, wp:inline, wp:anchor or a:graphic element, or a shape, picture,
// group or graphic frame. The text of a shape of a Word document and of a
// text body is drawn with it. [render.WithFonts] and the other options of
// painting apply.
//
// An object that is not painted is no error: the result says
// [render.ContentSkipped] or [render.PictureMissing]. A zero object or a size
// that is not positive fails with [diag.ErrInvalid].
//
// [diag.ErrInvalid]: recursiveai.org/go/onedocument/diag.ErrInvalid
func Paint(src Source, object markup.Node, width, height layout.Length, options ...render.Option) (*render.Result, error) {
	return PaintContext(context.Background(), src, object, width, height, options...)
}

// PaintContext is [Paint], stopping with the context's error when the context
// ends.
func PaintContext(ctx context.Context, src Source, object markup.Node, width, height layout.Length, options ...render.Option) (*render.Result, error) {
	if object.IsZero() || width <= 0 || height <= 0 {
		return nil, diag.NewError(diag.ErrInvalid, "render.option", diag.Location{}, "there is no object, or the size of the page is not positive")
	}
	c, err := paint.NewConfig(options)
	if err != nil {
		return nil, err
	}
	objects := paint.Objects{Part: src.Part, Package: src.Package, Drawing: src.Theme}
	if src.Package != nil {
		objects.Charts = paint.Charts(src.Package)
	}
	p := paint.NewPainter(ctx, c)
	p.AddPage(width, height)
	p.Object(&objects, object, layout.Rect{Width: width, Height: height})
	b, err := p.Finish()
	if err != nil {
		return nil, err
	}
	return paint.Wrap(b).(*render.Result), nil
}
