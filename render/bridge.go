package render

import (
	"context"
	"io"

	"recursiveai.org/go/onerender/pdf"

	"recursiveai.org/go/onedocument/internal/paint"
)

// The painting engine is package internal/paint, which this package imports.
// What the engine and the packages that drive it need from here is set on it.
func init() {
	paint.NewConfig = func(options any) (paint.Config, error) {
		o, _ := options.([]Option)
		return newConfig(o)
	}
	paint.Wrap = func(b *paint.Book) any { return wrap(b) }
	paint.NewPDF = func(ctx context.Context, b *paint.Book, options any) (paint.PDF, error) {
		o, _ := options.(PDFOptions)
		d := wrap(b)
		file, err := d.newPDF(ctx, o)
		if err != nil {
			return nil, err
		}
		return pdfSink{file}, nil
	}
}

// wrap returns a book as the Result it is to a caller.
func wrap(b *paint.Book) *Result {
	d := &Result{Title: b.Title, Language: b.Language, Report: Report(b.Report),
		Substitutions: b.Substitutions, Notes: b.Notes, book: b}
	for _, p := range b.Pages {
		d.Pages = append(d.Pages, wrapPage(p))
	}
	for _, c := range b.Conditions {
		d.Conditions = append(d.Conditions, Condition(c))
	}
	for _, r := range b.Diagrams {
		d.Diagrams = append(d.Diagrams, DiagramReport(r))
	}
	return d
}

func wrapPage(p *paint.Page) *Page {
	return &Page{Width: p.Width, Height: p.Height, List: p.List, headings: p.Headings, anchors: p.Anchors}
}

func (d *Result) localLinks() bool { return d.book != nil && d.book.LocalLinks }

type pdfSink struct{ file *pdf.Writer }

func (s pdfSink) AddPage(i int, page *paint.Page) error { return addPDFPage(s.file, i, wrapPage(page)) }

func (s pdfSink) Finish(w io.Writer) error {
	if _, err := s.file.Finish(w); err != nil {
		return pdfError(err)
	}
	return nil
}
