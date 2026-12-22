package spreadsheet

import (
	"bufio"
	"context"
	"io"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/numfmt"
)

// DisplayText returns the value as Excel shows it in a column of the default
// width: numbers and dates through the cell's number format, booleans as TRUE
// or FALSE, errors as their code. A formula shows the value stored with it.
func (c Cell) DisplayText() string {
	switch v := c.Value(); v.Type {
	case Number:
		s, _ := c.format().FormatNumber(v.Number, numfmt.Options{DateSystem: c.s.wb.dates})
		return s
	case String:
		s, _ := c.format().FormatText(v.Text, numfmt.Options{DateSystem: c.s.wb.dates})
		return s
	case Bool:
		if v.Bool {
			return "TRUE"
		}
		return "FALSE"
	case Error:
		return v.Text
	}
	return ""
}

// String returns [Cell.DisplayText].
func (c Cell) String() string { return c.DisplayText() }

// ExtractText returns the text of the workbook; see [Workbook.WriteText].
func (w *Workbook) ExtractText() (string, error) {
	var b strings.Builder
	err := w.WriteText(&b)
	return b.String(), err
}

// WriteText writes the strings of the worksheets, in tab order: a line for
// each row that holds any, the cells separated by tabs. Numbers, booleans and
// errors are not text and are left out; a sheet that cannot be read is skipped
// and listed by [Workbook.Defects].
func (w *Workbook) WriteText(out io.Writer) error {
	return w.WriteTextContext(context.Background(), out)
}

// WriteTextContext is [Workbook.WriteText], abandoned between rows when ctx
// is done, with the context's error. out is not closed.
func (w *Workbook) WriteTextContext(ctx context.Context, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b := bufio.NewWriter(out)
	for _, s := range w.sheets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.kind != Worksheet {
			continue
		}
		if err := s.Load(); err != nil {
			w.defect("xlsx.sheet-unreadable", diag.Dropped, "", err.Error())
			continue
		}
		for i := range s.data.rows {
			if err := ctx.Err(); err != nil {
				return err
			}
			r := &s.data.rows[i]
			any := false
			for j := range r.cells {
				x := &r.cells[j]
				if x.kind != kShared && x.kind != kStr && x.kind != kInline {
					continue
				}
				text := Cell{s, Ref{int(r.num), int(x.col)}}.str(x).text
				if text == "" {
					continue
				}
				if any {
					b.WriteByte('\t')
				}
				any = true
				b.WriteString(text)
			}
			if any {
				b.WriteByte('\n')
			}
		}
	}
	return b.Flush()
}
