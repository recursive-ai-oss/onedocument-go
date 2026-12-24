package csv

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/internal/atomicfile"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/internal/unseal"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// Read reads delimited text into a new workbook of one worksheet, each
// field typed by the [ValueParser] of [WithValues] and given the number format
// Excel would give it. An empty field makes no cell. Records past row 1,048,576
// and fields past column XFD are left out. What was repaired or left out is in
// the workbook's Defects; the report is what the workbook does not keep of
// what was read, so it lists what was left out. More cells than the MaxCells
// limit is an error. [NewReader] reads text that has no size.
func Read(r io.ReaderAt, size int64, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return ReadContext(context.Background(), r, size, opts...)
}

// ReadContext is [Read] that ends with the error of ctx once ctx is done. What
// it returns does not depend on ctx.
func ReadContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	if size < 0 {
		return nil, nil, diag.NewError(diag.ErrInvalid, "csv.size", diag.Location{}, "the size is negative")
	}
	check := stop.New(ctx)
	if err := check.Err(); err != nil {
		return nil, nil, err
	}
	wb, loss, err := read(io.NewSectionReader(r, 0, size), check, opts)
	return stop.Result(check, wb, loss, err)
}

// ReadBytes is [Read] of text held in memory.
func ReadBytes(b []byte, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return ReadContext(context.Background(), bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadBytesContext is [ReadBytes] under a context, as [ReadContext].
func ReadBytesContext(ctx context.Context, b []byte, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return ReadContext(ctx, bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadFile is [Read] of the file at path.
func ReadFile(path string, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return ReadFileContext(context.Background(), path, opts...)
}

// ReadFileContext is [ReadFile] under a context, as [ReadContext].
func ReadFileContext(ctx context.Context, path string, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	check := stop.New(ctx)
	if err := check.Err(); err != nil {
		return nil, nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	wb, loss, err := read(f, check, opts)
	return stop.Result(check, wb, loss, err)
}

func read(r io.Reader, check *stop.Check, opts []Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	c := newConfig(opts)
	lim := c.lim.WithDefaults()
	in := NewReader(r, opts...)
	wb := spreadsheet.New(spreadsheet.WithLimits(c.lim))
	sheet := wb.SheetAt(0)
	if c.sheetName != sheet.Name() {
		if err := sheet.SetName(c.sheetName); err != nil {
			return nil, nil, err
		}
	}
	if c.values.DateSystem != wb.DateSystem() {
		if err := wb.SetDateSystem(c.values.DateSystem); err != nil {
			return nil, nil, err
		}
	}
	formats := map[string]int{"": 0, "General": 0}
	row, cells := 0, 0
	dropped := false
	for in.Next() {
		if err := check.Step(); err != nil {
			return nil, nil, err
		}
		if row++; row > spreadsheet.MaxRows {
			dropped = true
			break
		}
		n := in.Len()
		if n > spreadsheet.MaxColumns {
			n, dropped = spreadsheet.MaxColumns, true
		}
		record := in.Record()
		for i := range n {
			var v Value
			if c.header && row == 1 {
				if record[i] != "" {
					v = Value{Kind: TextValue, Text: record[i]}
				}
			} else {
				v = c.values.Parse(record[i])
			}
			if v.Kind == EmptyValue {
				continue
			}
			if cells++; cells > lim.MaxCells {
				return nil, nil, limits.Exceeded("MaxCells", int64(lim.MaxCells), diag.Location{})
			}
			cell := sheet.CellAt(row, i+1)
			var err error
			switch v.Kind {
			case TextValue:
				err = cell.SetString(v.Text)
			case BooleanValue:
				err = cell.SetBool(v.Bool)
			case ErrorValue:
				err = cell.SetError(v.Text)
			default:
				err = cell.SetNumber(v.Number)
			}
			if err != nil {
				return nil, nil, err
			}
			style, ok := formats[v.Format]
			if !ok {
				if style, err = wb.Styles().Add(spreadsheet.Style{NumberFormat: v.Format}); err != nil {
					return nil, nil, err
				}
				formats[v.Format] = style
			}
			if style != 0 {
				if err := cell.SetStyleIndex(style); err != nil {
					return nil, nil, err
				}
			}
		}
	}
	if err := in.Err(); err != nil {
		return nil, nil, err
	}
	defects := in.Defects()
	loss := &diag.LossReport{}
	if dropped {
		const message = "records or fields that do not fit a worksheet were left out"
		defects = append(defects, diag.Defect{Code: "csv.grid-exceeded", Severity: diag.Dropped, Message: message})
		loss.Add("loss.grid", diag.Omitted, diag.Location{}, message)
	}
	bridge.AddDefects(wb, defects)
	return wb, loss, nil
}

// WriteSheet writes a worksheet from A1 to the last used row and column, one
// record per row and, as Excel does, every record with the same number of
// fields: empty rows are written too, and a cell that has only formatting
// counts as used. A formula cell gives its stored value, and one without a
// stored value its calculated result; see
// [spreadsheet.Workbook.SetDisplayCalculation]. It reports what delimited text
// cannot hold.
//
// A used range of more fields than the MaxCells limit of [WithLimits] is a
// [diag.LimitError], with nothing written: two cells far apart make a large
// file.
func WriteSheet(w io.Writer, s *spreadsheet.Sheet, opts ...Option) (*diag.LossReport, error) {
	return WriteSheetContext(context.Background(), w, s, opts...)
}

// WriteSheetContext is [WriteSheet], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func WriteSheetContext(ctx context.Context, w io.Writer, s *spreadsheet.Sheet, opts ...Option) (*diag.LossReport, error) {
	check := stop.New(ctx)
	w = atomicfile.Writer(ctx, w)
	c := newConfig(opts)
	if s == nil || s.Kind() != spreadsheet.Worksheet {
		return nil, diag.NewError(diag.ErrInvalid, "csv.not-a-worksheet", diag.Location{}, "there is no worksheet to write")
	}
	if err := s.Load(); err != nil {
		return nil, err
	}
	shown, blank, err := bridge.Shown(ctx, s.Workbook(), []string{s.Name()}, time.Time{})
	if err != nil {
		return nil, err
	}
	wb := shown.(*spreadsheet.Workbook)
	s = wb.Sheet(s.Name())
	if err := bridge.TextFits(s); err != nil {
		return nil, err
	}
	loss := &diag.LossReport{}
	lose := func(code, message string) {
		loss.Add(code, diag.Omitted, diag.Location{Sheet: s.Name()}, message)
	}
	if blank > 0 {
		lose("loss.formulas-not-calculated", "formulas that could not be calculated are left blank")
	}
	out := NewWriter(w, opts...)
	o := numfmt.Options{DateSystem: wb.DateSystem(), Locale: c.values.Locale, GeneralWidth: 20}
	formats := map[int]*numfmt.Format{}
	lastRow, width := 0, 0
	for cell := range s.Cells() {
		if err := check.Step(); err != nil {
			return nil, err
		}
		if at := cell.Ref(); used(cell) {
			lastRow, width = max(lastRow, at.Row), max(width, at.Column)
		}
	}
	if limit := c.lim.WithDefaults().MaxCells; width > 0 && lastRow > limit/width {
		return nil, limits.Exceeded("MaxCells", int64(limit), diag.Location{Sheet: s.Name()})
	}
	row, col := 1, 1
	// endRecord gives the record the fields that no cell gave and ends it.
	endRecord := func() {
		for ; col <= width; col++ {
			out.Text("")
		}
		out.EndRecord()
		row, col = row+1, 1
	}
	for cell := range s.Cells() {
		if err := check.Step(); err != nil {
			return nil, err
		}
		style := cell.StyleIndex()
		var format *numfmt.Format
		if style != 0 {
			lose("loss.cell-styles", "cell formatting is not kept")
			var ok bool
			if format, ok = formats[style]; !ok {
				code := cell.Style().NumberFormat
				if code != "" && code != "General" {
					format, _ = numfmt.Parse(code)
				}
				formats[style] = format
			}
		}
		if _, ok := cell.Formula(); ok {
			lose("loss.formulas", "formulas are written as their values")
		}
		if c.raw && format != nil {
			lose("loss.number-formats", "number formats are not applied")
		}
		v := cell.Value()
		if v.Type == spreadsheet.Empty {
			continue
		}
		at := cell.Ref()
		for row < at.Row {
			if err := check.Step(); err != nil {
				return nil, err
			}
			endRecord()
		}
		// The fields before this one that no cell gave.
		for col < at.Column {
			out.Text("")
			col++
		}
		col++
		switch v.Type {
		case spreadsheet.Number:
			if c.raw {
				out.Number(v.Number)
				break
			}
			f := format
			if f == nil {
				f = numfmt.MustParse("General")
			}
			shown, result := f.FormatNumber(v.Number, o)
			if result.Status != numfmt.OK {
				out.Number(v.Number)
				break
			}
			out.plain(shown)
		case spreadsheet.Bool:
			if v.Bool {
				out.plain("TRUE")
			} else {
				out.plain("FALSE")
			}
		case spreadsheet.Error:
			out.plain(v.Text)
		default:
			out.Text(v.Text)
		}
	}
	for row <= lastRow {
		if err := check.Step(); err != nil {
			return nil, err
		}
		endRecord()
	}
	for range len(s.MergedCells()) {
		lose("loss.merged-cells", "merged ranges are not kept")
	}
	if p := s.PageSetup(); p.Header+p.Footer+p.FirstHeader+p.FirstFooter+p.EvenHeader+p.EvenFooter != "" {
		lose("loss.headers-footers", "page headers and footers are not kept")
	}
	for range len(s.Comments()) + len(s.Tables()) {
		lose("loss.embedded-objects", "comments and tables are not kept")
	}
	for part := range s.Node().Elements() {
		// Charts and pictures.
		if part.LocalName() == "drawing" {
			lose("loss.embedded-objects", "drawings are not kept")
		}
	}
	for other := range wb.Sheets() {
		if other != s {
			lose("loss.sheets", "only one sheet is written")
		}
	}
	return loss, out.Flush()
}

// used reports whether a cell is part of the sheet's used range.
func used(c spreadsheet.Cell) bool {
	if c.StyleIndex() != 0 || c.Value().Type != spreadsheet.Empty {
		return true
	}
	_, formula := c.Formula()
	return formula
}

// firstSheet returns the first visible worksheet, or nil.
func firstSheet(wb *spreadsheet.Workbook) *spreadsheet.Sheet {
	for s := range wb.Sheets() {
		if s.Kind() == spreadsheet.Worksheet && s.Visibility() == spreadsheet.Visible {
			return s
		}
	}
	return nil
}

// Write is [WriteSheet] of the first visible worksheet.
func Write(w io.Writer, wb *spreadsheet.Workbook, opts ...Option) (*diag.LossReport, error) {
	return WriteContext(context.Background(), w, wb, opts...)
}

// WriteContext is [Write], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func WriteContext(ctx context.Context, w io.Writer, wb *spreadsheet.Workbook, opts ...Option) (*diag.LossReport, error) {
	if err := unseal.Refuse(wb.Encryption(), "delimited text"); err != nil {
		return nil, err
	}
	return WriteSheetContext(ctx, w, firstSheet(wb), opts...)
}

// WriteFile is [Write] to a file, through a temporary file that is renamed
// over it. A path ending in ".tsv" separates fields with tabs.
func WriteFile(path string, wb *spreadsheet.Workbook, opts ...Option) (loss *diag.LossReport, err error) {
	return WriteFileContext(context.Background(), path, wb, opts...)
}

// WriteFileContext is [WriteFile], abandoned with the error of ctx when ctx is
// done. An existing file is then left as it was, and no temporary file
// remains.
func WriteFileContext(ctx context.Context, path string, wb *spreadsheet.Workbook, opts ...Option) (loss *diag.LossReport, err error) {
	return atomicfile.WriteReportContext(ctx, path, func(w io.Writer) (*diag.LossReport, error) {
		return WriteContext(ctx, w, wb, append(forPath(path), opts...)...)
	})
}

func forPath(path string) []Option {
	if strings.EqualFold(filepath.Ext(path), ".tsv") {
		return []Option{WithDelimiter('\t')}
	}
	return nil
}
