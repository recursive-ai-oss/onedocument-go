package render

import (
	"context"

	"recursiveai.org/go/onedocument/internal/paint"
	"recursiveai.org/go/onedocument/layout"
)

// Metafile paints one EMF or WMF picture on a page of the given size, which the
// picture fills, so that it can be written as SVG, PDF or an image like any
// painting. [WithFonts] gives the fonts of its text, [WithMetafiles] its limits
// and fallback; [Result.Conditions] says what was left out or drawn
// otherwise. Data that cannot be read is no error: the page is blank and the
// document has [MetafileDamaged]. A size that is not positive fails with
// [diag.ErrInvalid].
//
// [diag.ErrInvalid]: recursiveai.org/go/onedocument/diag.ErrInvalid
func Metafile(data []byte, width, height layout.Length, options ...Option) (*Result, error) {
	return MetafileContext(context.Background(), data, width, height, options...)
}

// MetafileContext is [Metafile], stopping with the context's error when the
// context ends.
func MetafileContext(ctx context.Context, data []byte, width, height layout.Length, options ...Option) (*Result, error) {
	if width <= 0 || height <= 0 {
		return nil, invalid("the size of the page is not positive")
	}
	c, err := newConfig(options)
	if err != nil {
		return nil, err
	}
	b, err := paint.Metafile(ctx, c, data, width, height)
	if err != nil {
		return nil, err
	}
	return wrap(b), nil
}
