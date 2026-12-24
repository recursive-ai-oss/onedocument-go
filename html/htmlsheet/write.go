// Package htmlsheet writes a workbook as HTML.
//
// Look at the report for what the text form leaves out.
//
//	m, err := spreadsheet.OpenFile("book.xlsx")
//	if err != nil {
//		return err
//	}
//	defer m.Close()
//	lost, err := htmlsheet.WriteFile("out.html", m)
//	if err != nil {
//		return err
//	}
//	fmt.Println(lost.Losses())
package htmlsheet

import (
	"context"
	"io"

	"recursiveai.org/go/onedocument/internal/stop"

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
// stored results, or calculated ones where the file has none
// (see [spreadsheet.Workbook.SetDisplayCalculation]), merged ranges are spans. Hidden sheets, rows and columns are
// left out unless [html.IncludeHidden] is given. The report names what was
// left out: hidden content, formulas, comments, drawings and links that may
// not be followed or lead into the workbook. A part of wb that cannot be
// parsed is an error, as are errors of w.
func Write(w io.Writer, wb *spreadsheet.Workbook, opts ...html.Option) (*diag.LossReport, error) {
	return WriteContext(context.Background(), w, wb, opts...)
}

// WriteContext is [Write], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func WriteContext(ctx context.Context, w io.Writer, wb *spreadsheet.Workbook, opts ...html.Option) (*diag.LossReport, error) {
	if err := unseal.Refuse(wb.Encryption(), "HTML"); err != nil {
		return nil, err
	}
	check := stop.New(ctx)
	w = atomicfile.Writer(ctx, w)
	c := htmlwrite.NewConfig(opts)
	loss := &diag.LossReport{}
	text, err := sheetflow.Convert(wb, "html", c.IncludeHidden, loss, check)
	if err != nil {
		return nil, err
	}
	if err := check.Err(); err != nil {
		return nil, err
	}
	if err := htmlwrite.Write(w, text, c, loss); err != nil {
		return nil, err
	}
	// The rows are made while they are written, and stop when ctx is done.
	if err := check.Err(); err != nil {
		return nil, err
	}
	return loss, nil
}

// WriteFile is [Write] to the file at path, which is replaced in one step and
// only when writing succeeds.
func WriteFile(path string, wb *spreadsheet.Workbook, opts ...html.Option) (*diag.LossReport, error) {
	return WriteFileContext(context.Background(), path, wb, opts...)
}

// WriteFileContext is [WriteFile], abandoned with the error of ctx when ctx is
// done. An existing file is then left as it was, and no temporary file
// remains.
func WriteFileContext(ctx context.Context, path string, wb *spreadsheet.Workbook, opts ...html.Option) (*diag.LossReport, error) {
	return atomicfile.WriteReportContext(ctx, path, func(w io.Writer) (*diag.LossReport, error) {
		return WriteContext(ctx, w, wb, opts...)
	})
}
