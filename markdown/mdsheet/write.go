// Package mdsheet writes a workbook as Markdown.
package mdsheet

import (
	"io"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/internal/mdwrite"
	"recursiveai.org/go/onedocument/internal/sheetflow"
	"recursiveai.org/go/onedocument/internal/unseal"
	"recursiveai.org/go/onedocument/markdown"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// Write writes wb as Markdown: for each visible worksheet a heading and a
// pipe table whose first row is the header. Cells show what their number
// formats make of them and formulas their cached results. Hidden sheets, rows
// and columns are left out unless [markdown.IncludeHidden] is given. The
// report names what was left out. Text is escaped so that it never reads as
// markup.
func Write(w io.Writer, wb *spreadsheet.Workbook, opts ...markdown.WriteOption) (*diag.LossReport, error) {
	if err := unseal.Refuse(wb.Encryption(), "Markdown"); err != nil {
		return nil, err
	}
	c := mdwrite.NewConfig(opts)
	loss := &diag.LossReport{}
	text, err := sheetflow.Convert(wb, "markdown", c.IncludeHidden, loss)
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
func WriteFile(path string, wb *spreadsheet.Workbook, opts ...markdown.WriteOption) (*diag.LossReport, error) {
	return atomicfile.WriteReport(path, func(w io.Writer) (*diag.LossReport, error) { return Write(w, wb, opts...) })
}
