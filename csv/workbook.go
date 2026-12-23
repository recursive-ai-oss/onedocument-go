package csv

import (
	"io"
	"os"
	"path/filepath"
	"recursiveai.org/go/onedocument/internal/unseal"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// ReadWorkbook reads delimited text into a new workbook of one worksheet, each
// field typed by the [ValueParser] of [WithValues] and given the number format
// Excel would give it. An empty field makes no cell. It returns what was
// repaired or dropped: records past row 1,048,576 and fields past column XFD
// are left out. More cells than the MaxCells limit is an error.
func ReadWorkbook(r io.Reader, opts ...Option) (*spreadsheet.Workbook, []diag.Defect, error) {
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
		if row++; row > spreadsheet.MaxRows {
			dropped = true
			break
		}
		n := in.Len()
		if n > spreadsheet.MaxCols {
			n, dropped = spreadsheet.MaxCols, true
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
	if dropped {
		defects = append(defects, diag.Defect{Code: "csv.grid-exceeded", Severity: diag.Dropped,
			Message: "records or fields that do not fit a worksheet were left out"})
	}
	return wb, defects, nil
}

// WriteSheet writes the cells of a worksheet, from A1 to the last used row and
// column, one record per row. A formula cell gives its stored value. It
// reports what delimited text cannot hold.
func WriteSheet(w io.Writer, s *spreadsheet.Sheet, opts ...Option) (*diag.LossReport, error) {
	c := newConfig(opts)
	if s == nil || s.Kind() != spreadsheet.Worksheet {
		return nil, diag.NewError(diag.ErrInvalid, "csv.not-a-worksheet", diag.Location{}, "there is no worksheet to write")
	}
	if err := s.Load(); err != nil {
		return nil, err
	}
	wb := s.Workbook()
	loss := &diag.LossReport{}
	lose := func(code, message string) {
		loss.Add(code, diag.Omitted, diag.Location{Sheet: s.Name()}, message)
	}
	out := NewWriter(w, opts...)
	o := numfmt.Options{DateSystem: wb.DateSystem(), Locale: c.values.Locale, GeneralWidth: 20}
	formats := map[int]*numfmt.Format{}
	row, col := 1, 1
	for cell := range s.Cells() {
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
			out.EndRecord()
			row, col = row+1, 1
		}
		// The fields before this one that no cell gave.
		for col < at.Col {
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
	if col > 1 {
		out.EndRecord()
	}
	for range len(s.MergedCells()) {
		lose("loss.merged-cells", "merged ranges are not kept")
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

// firstSheet returns the first visible worksheet, or nil.
func firstSheet(wb *spreadsheet.Workbook) *spreadsheet.Sheet {
	for s := range wb.Sheets() {
		if s.Kind() == spreadsheet.Worksheet && s.Visibility() == spreadsheet.Visible {
			return s
		}
	}
	return nil
}

// WriteWorkbook is [WriteSheet] of the first visible worksheet.
func WriteWorkbook(w io.Writer, wb *spreadsheet.Workbook, opts ...Option) (*diag.LossReport, error) {
	if err := unseal.Refuse(wb.Encryption(), "delimited text"); err != nil {
		return nil, err
	}
	return WriteSheet(w, firstSheet(wb), opts...)
}

// SaveFile writes the first visible worksheet to a file, through a temporary
// file that is renamed over it. A path ending in ".tsv" separates fields with
// tabs.
func SaveFile(path string, wb *spreadsheet.Workbook, opts ...Option) error {
	return replace(path, func(f io.Writer) error {
		_, err := WriteWorkbook(f, wb, append(forPath(path), opts...)...)
		return err
	})
}

func forPath(path string) []Option {
	if strings.EqualFold(filepath.Ext(path), ".tsv") {
		return []Option{WithDelimiter('\t')}
	}
	return nil
}

// replace writes a file beside path and renames it over path.
func replace(path string, write func(io.Writer) error) (err error) {
	mode := os.FileMode(0o644)
	if st, e := os.Stat(path); e == nil {
		mode = st.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	if err = write(f); err != nil {
		return err
	}
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
