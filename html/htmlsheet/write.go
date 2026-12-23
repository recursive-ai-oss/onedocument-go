// Package htmlsheet writes a workbook as HTML.
package htmlsheet

import (
	"io"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/html"
	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/internal/htmlwrite"
	"recursiveai.org/go/onedocument/internal/sheetflow"
	"recursiveai.org/go/onedocument/internal/unseal"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// Write writes wb as an HTML5 page with a heading and a table for each visible
// worksheet. Cells show what their number formats make of them, formulas their
// cached results, merged ranges are spans. Hidden sheets, rows and columns are
// left out unless [html.IncludeHidden] is given. The report names what was
// left out: hidden content, formulas, comments, drawings and links that may
// not be followed or lead into the workbook. A part of wb that cannot be
// parsed is an error, as are errors of w.
func Write(w io.Writer, wb *spreadsheet.Workbook, opts ...html.Option) (*diag.LossReport, error) {
	if err := unseal.Refuse(wb.Encryption(), "HTML"); err != nil {
		return nil, err
	}
	c := htmlwrite.NewConfig(opts)
	loss := &diag.LossReport{}
	text, err := sheetflow.Convert(wb, "html", c.IncludeHidden, loss)
	if err != nil {
		return nil, err
	}
	if err := htmlwrite.Write(w, text, c, loss); err != nil {
		return nil, err
	}
	return loss, nil
}

// WriteFile is [Write] to the file at path, which is replaced in one step and
// only when writing succeeds.
func WriteFile(path string, wb *spreadsheet.Workbook, opts ...html.Option) (*diag.LossReport, error) {
	return atomicfile.WriteReport(path, func(w io.Writer) (*diag.LossReport, error) { return Write(w, wb, opts...) })
}
