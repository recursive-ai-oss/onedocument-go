// Package htmlslides writes a presentation as HTML.
//
// Look at the report for what the text form leaves out.
//
//	m, err := presentation.OpenFile("deck.pptx")
//	if err != nil {
//		return err
//	}
//	defer m.Close()
//	lost, err := htmlslides.WriteFile("out.html", m)
//	if err != nil {
//		return err
//	}
//	fmt.Println(lost.Losses())
package htmlslides

import (
	"context"
	"io"

	"recursiveai.org/go/onedocument/internal/stop"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/html"
	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/internal/htmlwrite"
	"recursiveai.org/go/onedocument/internal/slideflow"
	"recursiveai.org/go/onedocument/internal/unseal"
	"recursiveai.org/go/onedocument/presentation"
)

// Write writes p as an HTML5 page with a section for each slide: the title as
// a heading, the text of the other shapes in shape order, tables, pictures and
// speaker notes. Hidden slides and shapes are left out unless
// [html.IncludeHidden] is given. The report names what was left out; layout,
// masters and positions are not written. A part of p that cannot be parsed is
// an error, as are errors of w.
func Write(w io.Writer, p *presentation.Presentation, opts ...html.Option) (*diag.LossReport, error) {
	return WriteContext(context.Background(), w, p, opts...)
}

// WriteContext is [Write], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func WriteContext(ctx context.Context, w io.Writer, p *presentation.Presentation, opts ...html.Option) (*diag.LossReport, error) {
	if err := unseal.Refuse(p.Encryption(), "HTML"); err != nil {
		return nil, err
	}
	check := stop.New(ctx)
	w = atomicfile.Writer(ctx, w)
	c := htmlwrite.NewConfig(opts)
	loss := &diag.LossReport{}
	text, err := slideflow.Convert(p, "html", c.IncludeHidden, false, loss, check)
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
func WriteFile(path string, p *presentation.Presentation, opts ...html.Option) (*diag.LossReport, error) {
	return WriteFileContext(context.Background(), path, p, opts...)
}

// WriteFileContext is [WriteFile], abandoned with the error of ctx when ctx is
// done. An existing file is then left as it was, and no temporary file
// remains.
func WriteFileContext(ctx context.Context, path string, p *presentation.Presentation, opts ...html.Option) (*diag.LossReport, error) {
	return atomicfile.WriteReportContext(ctx, path, func(w io.Writer) (*diag.LossReport, error) {
		return WriteContext(ctx, w, p, opts...)
	})
}
