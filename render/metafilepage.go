package render

import (
	"context"

	"recursiveai.org/go/onedocument/layout"
)

// Metafile paints one EMF or WMF picture on a page of the given size, which the
// picture fills, so that it can be written as SVG, PDF or an image like any
// painting. [WithFonts] gives the fonts of its text, [WithMetafiles] its limits
// and fallback; [Document.Conditions] says what was left out or drawn
// otherwise. Data that cannot be read is no error: the page is blank and the
// document has [MetafileDamaged]. A size that is not positive fails with
// [diag.ErrInvalid].
//
// [diag.ErrInvalid]: recursiveai.org/go/onedocument/diag.ErrInvalid
func Metafile(data []byte, width, height layout.Length, options ...Option) (*Document, error) {
	return MetafileContext(context.Background(), data, width, height, options...)
}

// MetafileContext is [Metafile], stopping with the context's error when the
// context ends.
func MetafileContext(ctx context.Context, data []byte, width, height layout.Length, options ...Option) (*Document, error) {
	if width <= 0 || height <= 0 {
		return nil, invalid("the size of the page is not positive")
	}
	p := NewPainter(ctx, options...)
	p.AddPage(width, height)
	p.metafile(data, pxRect(layout.Rect{Width: width, Height: height}))
	return p.Finish()
}
