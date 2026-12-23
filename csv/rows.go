package csv

import (
	"context"
	"io"
	"iter"
	"os"
	"slices"
	"strconv"
	"time"

	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/internal/stop"

	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// RowsOf reads the records left in in as values of T, one at a time, bound as
// [spreadsheet.RowsOf] binds the rows of a sheet. The first record with a
// field is the header. An error is yielded once, with the zero value, and ends
// the iteration.
func RowsOf[T any](in *Reader, opts ...spreadsheet.BindOption) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var zero T
		b, err := spreadsheet.NewRowBinder[T](opts...)
		if err != nil {
			yield(zero, err)
			return
		}
		var cells []spreadsheet.Value
		header := b.HasHeader()
		for row := 1; in.Next(); row++ {
			clear(cells)
			cells = cells[:0]
			filled := false
			for i, s := range in.Record() {
				v := spreadsheet.Value{}
				if s != "" {
					v, filled = spreadsheet.Value{Type: spreadsheet.String, Text: s}, true
				} else if i >= spreadsheet.MaxColumns {
					break
				}
				cells = append(cells, v)
			}
			if header {
				if !filled {
					continue
				}
				header = false
				if err := b.ReadHeader(cells); err != nil {
					yield(zero, err)
					return
				}
				continue
			}
			v, ok, err := b.Read(row, cells)
			if err != nil {
				yield(zero, err)
				return
			}
			if ok && !yield(v, nil) {
				return
			}
		}
		if err := in.Err(); err != nil {
			yield(zero, err)
		}
	}
}

// ReadRowsFile reads the rows of a CSV or TSV file as values of T. A path ending in
// ".tsv" is read with tabs; otherwise the delimiter is detected. The first
// record names the columns; the "col" tag of a field and the types it may have
// are those of [spreadsheet.RowBinder].
func ReadRowsFile[T any](path string, opts ...spreadsheet.BindOption) ([]T, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []T
	for v, err := range RowsOf[T](NewReader(f, forPath(path)...), opts...) {
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// WriteRows writes rows to out with a header record, and flushes it. A date is written
// as yyyy-mm-dd, with " hh:mm:ss" when it has a time of day, a number in full.
func WriteRows[T any](out *Writer, rows []T, opts ...spreadsheet.BindOption) error {
	return WriteRowSeq(out, slices.Values(rows), opts...)
}

// WriteRowSeq is [WriteRows] of a sequence, which is written as it is produced.
func WriteRowSeq[T any](out *Writer, rows iter.Seq[T], opts ...spreadsheet.BindOption) error {
	b, err := spreadsheet.NewRowBinder[T](opts...)
	if err != nil {
		return err
	}
	b.SetSource("", numfmt.Date1900)
	header := b.Header()
	if b.HasHeader() {
		if err := out.Write(header); err != nil {
			return err
		}
	}
	formats := map[string]*numfmt.Format{}
	var cells []spreadsheet.OutCell
	row := 1
	for v := range rows {
		row++
		if cells, err = b.Append(cells[:0], row, &v); err != nil {
			return err
		}
		col := 1
		for _, c := range cells {
			for ; col < c.Column; col++ {
				out.Text("")
			}
			col++
			switch {
			case !c.Time.IsZero():
				layout := time.DateOnly
				if h, m, s := c.Time.Clock(); h != 0 || m != 0 || s != 0 {
					layout = time.DateTime
				}
				out.plain(c.Time.Format(layout))
			case c.Value.Type == spreadsheet.Number:
				f, ok := formats[c.NumberFormat]
				if !ok && c.NumberFormat != "" {
					f, _ = numfmt.Parse(c.NumberFormat)
					formats[c.NumberFormat] = f
				}
				// Only a time needs its format to be read back.
				if f != nil && f.Category() == numfmt.CategoryTime {
					shown, _ := f.FormatNumber(c.Value.Number, numfmt.Options{})
					out.plain(shown)
				} else {
					out.Number(c.Value.Number)
				}
			case c.Value.Type == spreadsheet.Bool:
				if c.Value.Bool {
					out.plain("TRUE")
				} else {
					out.plain("FALSE")
				}
			default:
				// Digits of a whole number too large for a spreadsheet are
				// still a number.
				if _, err := strconv.ParseInt(c.Value.Text, 10, 64); err == nil && len(c.Value.Text) >= 16 {
					out.plain(c.Value.Text)
				} else {
					out.Text(c.Value.Text)
				}
			}
		}
		for ; col <= len(header); col++ {
			out.Text("")
		}
		out.EndRecord()
		if out.err != nil {
			return out.err
		}
	}
	return out.Flush()
}

// WriteRowsFile is [WriteRows] to a file, which is replaced only once all is written. A
// path ending in ".tsv" separates fields with tabs.
func WriteRowsFile[T any](path string, rows []T, opts ...spreadsheet.BindOption) error {
	return WriteRowsFileContext(context.Background(), path, rows, opts...)
}

// WriteRowsFileContext is [WriteRowsFile], abandoned with the error of ctx when ctx is
// done. An existing file is then left as it was, and no temporary file
// remains.
func WriteRowsFileContext[T any](ctx context.Context, path string, rows []T, opts ...spreadsheet.BindOption) error {
	return atomicfile.Write(ctx, path, nil, func(w io.Writer) error {
		check := stop.New(ctx)
		err := WriteRowSeq(NewWriter(w, forPath(path)...), stop.Seq(check, slices.Values(rows)), opts...)
		if e := check.Err(); e != nil {
			return e
		}
		return err
	})
}
