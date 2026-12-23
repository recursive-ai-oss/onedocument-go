// Package mdslides writes a presentation as Markdown.
//
// Look at the report for what the text form leaves out.
//
//	m, err := presentation.OpenFile("deck.pptx")
//	if err != nil {
//		return err
//	}
//	defer m.Close()
//	lost, err := mdslides.WriteFile("out.md", m)
//	if err != nil {
//		return err
//	}
//	fmt.Println(lost.Losses())
package mdslides

import (
	"context"
	"io"

	"recursiveai.org/go/onedocument/internal/stop"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/internal/mdwrite"
	"recursiveai.org/go/onedocument/internal/slideflow"
	"recursiveai.org/go/onedocument/internal/unseal"
	"recursiveai.org/go/onedocument/markdown"
	"recursiveai.org/go/onedocument/presentation"
)

// Write writes p as Markdown: for each slide a heading "Slide n: Title", the
// text of the other shapes in shape order, body placeholders as lists, tables,
// pictures and speaker notes under "Notes". Hidden slides and shapes are left
// out unless [markdown.IncludeHidden] is given. The report names what was left
// out. Text is escaped so that it never reads as markup.
func Write(w io.Writer, p *presentation.Presentation, opts ...markdown.WriteOption) (*diag.LossReport, error) {
	return WriteContext(context.Background(), w, p, opts...)
}

// WriteContext is [Write], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func WriteContext(ctx context.Context, w io.Writer, p *presentation.Presentation, opts ...markdown.WriteOption) (*diag.LossReport, error) {
	if err := unseal.Refuse(p.Encryption(), "Markdown"); err != nil {
		return nil, err
	}
	check := stop.New(ctx)
	w = atomicfile.Writer(ctx, w)
	c := mdwrite.NewConfig(opts)
	loss := &diag.LossReport{}
	text, err := slideflow.Convert(p, "markdown", c.IncludeHidden, true, loss, check)
	if err != nil {
		return nil, err
	}
	if err := check.Err(); err != nil {
		return nil, err
	}
	if err := mdwrite.Write(w, text, c, loss); err != nil {
		return nil, err
	}
	return loss, nil
}

// WriteFile is [Write] to the file at path, which is replaced in one step and
// only when writing succeeds.
func WriteFile(path string, p *presentation.Presentation, opts ...markdown.WriteOption) (*diag.LossReport, error) {
	return WriteFileContext(context.Background(), path, p, opts...)
}

// WriteFileContext is [WriteFile], abandoned with the error of ctx when ctx is
// done. An existing file is then left as it was, and no temporary file
// remains.
func WriteFileContext(ctx context.Context, path string, p *presentation.Presentation, opts ...markdown.WriteOption) (*diag.LossReport, error) {
	return atomicfile.WriteReportContext(ctx, path, func(w io.Writer) (*diag.LossReport, error) {
		return WriteContext(ctx, w, p, opts...)
	})
}
