package render

import (
	"context"
	"errors"
	"io"

	"recursiveai.org/go/onerender"
	"recursiveai.org/go/onerender/pdf"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/paint"
)

// PDFProfile selects the conformance claims a PDF file makes. Profiles
// combine.
type PDFProfile uint8

// The profiles.
const (
	// PDFUA1 claims PDF/UA-1 (ISO 14289-1). It needs a title.
	PDFUA1 PDFProfile = 1 << iota
	// PDFA2a claims PDF/A-2a (ISO 19005-2, level A).
	PDFA2a
)

// PDFOptions say how a PDF file is written. The zero value writes a tagged,
// compressed file that claims no profile.
type PDFOptions struct {
	// Title, Author, Subject and Keywords are the document information. An
	// empty Title is that of the [Result].
	Title, Author, Subject, Keywords string
	// Language is a BCP 47 tag; empty is that of the Document.
	Language string
	Profile  PDFProfile
	// Untagged leaves out the structure of the document.
	Untagged bool
	// Uncompressed leaves pages and pictures unfiltered.
	Uncompressed bool
}

// WritePDF writes the pages as a PDF file: text as text in embedded fonts,
// shapes as vectors, headings, lists, tables and figures as the structure of
// the file, headings as its outline and links to web, mail and
// telephone addresses and places in the document, and to files only with
// [WithLocalLinks].
// Effects that PDF cannot express, such as blurred shadows, are pictures. The
// same document and options give the same bytes.
//
// It fails with [diag.ErrInvalid] for a document without pages, with
// [diag.ErrUnsupported] when the profile asked for cannot be met, and with
// [diag.ErrLimit] for a page larger than a PDF holds.
func (d *Result) WritePDF(w io.Writer, o PDFOptions) error {
	return d.WritePDFContext(context.Background(), w, o)
}

// WritePDFContext is [Result.WritePDF], stopping with the context's error
// when the context ends.
func (d *Result) WritePDFContext(ctx context.Context, w io.Writer, o PDFOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(d.Pages) == 0 {
		return noPages()
	}
	file, err := d.newPDF(ctx, o)
	if err != nil {
		return err
	}
	for i, page := range d.Pages {
		if err := addPDFPage(file, i, page); err != nil {
			return err
		}
	}
	if _, err := file.Finish(w); err != nil {
		return pdfError(err)
	}
	return nil
}

func noPages() error {
	return diag.NewError(diag.ErrInvalid, "render.no-pages", diag.Location{}, "there is no page to write")
}

func pdfError(err error) error {
	switch {
	case errors.Is(err, onerender.ErrLimit) || errors.Is(err, onerender.ErrInvalidArgument):
		return diag.NewError(diag.ErrLimit, "render.pdf", diag.Location{}, err.Error())
	case errors.Is(err, pdf.ErrRender):
		return diag.NewError(diag.ErrUnsupported, "render.pdf-profile", diag.Location{}, err.Error())
	}
	return err
}

// newPDF starts the file that the pages of d go into.
func (d *Result) newPDF(ctx context.Context, o PDFOptions) (*pdf.Writer, error) {
	if o.Title == "" {
		o.Title = d.Title
	}
	if o.Language == "" {
		o.Language = d.Language
	}
	// Both profiles ask for a language; "und" says that none is known.
	if o.Language == "" && o.Profile != 0 {
		o.Language = "und"
	}
	var profile pdf.Profile
	if o.Profile&PDFUA1 != 0 {
		profile |= pdf.PDFUA1
	}
	if o.Profile&PDFA2a != 0 {
		profile |= pdf.PDFA2a
	}
	file, err := pdf.NewWriterContext(ctx, pdf.Options{
		Metadata: pdf.Metadata{Title: o.Title, Author: o.Author, Subject: o.Subject, Keywords: o.Keywords, Language: o.Language},
		Profile:  profile, Untagged: o.Untagged, Uncompressed: o.Uncompressed,
		// Addresses are filtered when painted.
		Links: pdf.LinksAll, Pixels: d, MaxPages: DefaultMaxPages,
	})
	if err != nil {
		return nil, pdfError(err)
	}
	return file, nil
}

// addPDFPage writes page i of the file.
func addPDFPage(file *pdf.Writer, i int, page *Page) error {
	if err := file.AddPage(page.List, paint.Px(page.Width), paint.Px(page.Height)); err != nil {
		return pdfError(err)
	}
	for _, a := range page.anchors {
		if err := file.AddDestination(a.Name, i, a.Y); err != nil {
			return pdfError(err)
		}
	}
	for _, h := range page.headings {
		if err := file.AddBookmark(h.Title, h.Level, i, h.Y); err != nil {
			return pdfError(err)
		}
	}
	return nil
}
