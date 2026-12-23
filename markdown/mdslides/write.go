// Package mdslides writes a presentation as Markdown.
package mdslides

import (
	"io"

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
	if err := unseal.Refuse(p.Encryption(), "Markdown"); err != nil {
		return nil, err
	}
	c := mdwrite.NewConfig(opts)
	loss := &diag.LossReport{}
	text, err := slideflow.Convert(p, "markdown", c.IncludeHidden, true, loss)
	if err != nil {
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
	return atomicfile.WriteReport(path, func(w io.Writer) (*diag.LossReport, error) { return Write(w, p, opts...) })
}
