// Package htmldoc reads HTML into a word-processing document and writes a
// document as HTML.
//
// Look at the report for what the text form leaves out.
//
//	m, err := document.OpenFile("report.docx")
//	if err != nil {
//		return err
//	}
//	defer m.Close()
//	lost, err := htmldoc.WriteFile("out.html", m)
//	if err != nil {
//		return err
//	}
//	fmt.Println(lost.Losses())
package htmldoc

import (
	"context"
	"io"

	"recursiveai.org/go/onedocument/internal/stop"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/html"
	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/internal/docflow"
	"recursiveai.org/go/onedocument/internal/htmlwrite"
	"recursiveai.org/go/onedocument/internal/unseal"
)

// Write writes d as an HTML5 page and reports what HTML, or this writer,
// cannot hold: comments, headers and footers, tracked changes (written as
// accepted), shapes, pictures browsers do not show and links that may not be
// followed. Hidden text is left out and reported unless [html.IncludeHidden]
// is given. The output depends only on d and the options. A part of d that
// cannot be parsed is an error, as are errors of w.
func Write(w io.Writer, d *document.Document, opts ...html.Option) (*diag.LossReport, error) {
	return WriteContext(context.Background(), w, d, opts...)
}

// WriteContext is [Write], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func WriteContext(ctx context.Context, w io.Writer, d *document.Document, opts ...html.Option) (*diag.LossReport, error) {
	if err := unseal.Refuse(d.Encryption(), "HTML"); err != nil {
		return nil, err
	}
	check := stop.New(ctx)
	w = atomicfile.Writer(ctx, w)
	c := htmlwrite.NewConfig(opts)
	loss := &diag.LossReport{}
	text, err := docflow.Convert(d, "html", c.IncludeHidden, loss, check)
	if err != nil {
		return nil, err
	}
	if err := check.Err(); err != nil {
		return nil, err
	}
	if err := htmlwrite.Write(w, text, c, loss); err != nil {
		return nil, err
	}
	return loss, nil
}

// WriteFile is [Write] to the file at path, which is replaced in one step and
// only when writing succeeds.
func WriteFile(path string, d *document.Document, opts ...html.Option) (*diag.LossReport, error) {
	return WriteFileContext(context.Background(), path, d, opts...)
}

// WriteFileContext is [WriteFile], abandoned with the error of ctx when ctx is
// done. An existing file is then left as it was, and no temporary file
// remains.
func WriteFileContext(ctx context.Context, path string, d *document.Document, opts ...html.Option) (*diag.LossReport, error) {
	return atomicfile.WriteReportContext(ctx, path, func(w io.Writer) (*diag.LossReport, error) {
		return WriteContext(ctx, w, d, opts...)
	})
}
