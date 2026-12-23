// Package pagesink lets a caller that wants only a file take pages as they are
// made, so that a long document is not held in memory page by page. It travels
// in the context, which keeps it out of the exported options.
package pagesink

import (
	"context"
	"errors"
	"io"
)

// PDF asks the painter to write each page to a PDF file when the next one is
// started, and to drop what was painted.
type PDF struct {
	W io.Writer
	// Options is the render.PDFOptions of the file.
	Options any
	// Done is set when the file has been written.
	Done bool
}

// Layout takes the pages of a Word document as layout finishes them.
type Layout struct {
	// Page is given a *flow.Page, which layout empties afterwards.
	Page func(page, inlineText any)
}

// ErrRestart is returned by a layout that has given out pages and then found
// that what it shows depends on where later content lands. The caller discards
// what it took and lays out without a sink.
var ErrRestart = errors.New("pagesink: the layout needs more than one pass")

type (
	pdfKey    struct{}
	layoutKey struct{}
)

// WithPDF returns a context that carries p.
func WithPDF(ctx context.Context, p *PDF) context.Context {
	return context.WithValue(ctx, pdfKey{}, p)
}

// PDFFrom returns the request of the context, or nil.
func PDFFrom(ctx context.Context) *PDF {
	p, _ := ctx.Value(pdfKey{}).(*PDF)
	return p
}

// WithLayout returns a context that carries l.
func WithLayout(ctx context.Context, l *Layout) context.Context {
	return context.WithValue(ctx, layoutKey{}, l)
}

// LayoutFrom returns the sink of the context, or nil.
func LayoutFrom(ctx context.Context) *Layout {
	l, _ := ctx.Value(layoutKey{}).(*Layout)
	return l
}
