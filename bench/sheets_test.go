package bench

// The spreadsheet rows.

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"strconv"
	"testing"

	extrame "github.com/extrame/xls"
	tealeg "github.com/tealeg/xlsx/v3"
	"github.com/thedatashed/xlsxreader"
	"github.com/xuri/excelize/v2"

	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xlsb"
)

// readOurs reads the value sheet of an .xlsx with the streaming reader.
func readOurs(data []byte) (digest, error) {
	var d digest
	wb, err := spreadsheet.OpenBytes(data)
	if err != nil {
		return d, err
	}
	defer wb.Close()
	rs, err := wb.Sheet("Data").Stream()
	if err != nil {
		return d, err
	}
	defer rs.Close()
	for r, err := range rs.Rows() {
		if err != nil {
			return d, err
		}
		d.row(r)
	}
	return d, nil
}

func readExcelize(data []byte) (digest, error) {
	var d digest
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return d, err
	}
	defer f.Close()
	rs, err := f.Rows("Data")
	if err != nil {
		return d, err
	}
	for rs.Next() {
		cols, err := rs.Columns(excelize.Options{RawCellValue: true})
		if err != nil {
			return d, err
		}
		for j, s := range cols {
			if err := d.field(j, s); err != nil {
				return d, err
			}
		}
	}
	return d, rs.Close()
}

func readXlsxreader(data []byte) (digest, error) {
	var d digest
	f, err := xlsxreader.NewReader(data)
	if err != nil {
		return d, err
	}
	for r := range f.ReadRows("Data") {
		if r.Error != nil {
			return d, r.Error
		}
		for _, c := range r.Cells {
			if err := d.field(c.ColumnIndex(), c.Value); err != nil {
				return d, err
			}
		}
	}
	return d, nil
}

// checkBooks checks a written workbook with this library's reader and with
// excelize's.
func checkBooks(want digest) func(any) error {
	return func(out any) error {
		for _, read := range []func([]byte) (digest, error){readOurs, readExcelize} {
			got, err := read(out.([]byte))
			if err != nil {
				return err
			}
			if err := same(want.String())(got); err != nil {
				return err
			}
		}
		return nil
	}
}

func writeOurs(w io.Writer, rows int, values []any) error {
	sw := spreadsheet.NewStreamWriter(w)
	sheet, err := sw.NewSheet("Data", spreadsheet.SheetOptions{})
	if err != nil {
		return err
	}
	for i := range rows {
		for j := range columns {
			values[j] = value(i, j)
		}
		if err := sheet.WriteRow(values...); err != nil {
			return err
		}
	}
	return sw.Close()
}

func writeExcelize(w io.Writer, rows int, values []any) error {
	f := excelize.NewFile()
	defer f.Close()
	if err := f.SetSheetName("Sheet1", "Data"); err != nil {
		return err
	}
	sw, err := f.NewStreamWriter("Data")
	if err != nil {
		return err
	}
	for i := range rows {
		for j := range columns {
			values[j] = value(i, j)
		}
		if err := sw.SetRow("A"+strconv.Itoa(i+1), values); err != nil {
			return err
		}
	}
	if err := sw.Flush(); err != nil {
		return err
	}
	return f.Write(w)
}

const edited = 1234.5 // the new value of B2, which held 0.25

func fromXLS(wb *spreadsheet.Workbook) (digest, error) {
	var d digest
	for c := range wb.Sheet("Data").Cells() {
		v, col := c.Value(), c.Ref().Column-1
		switch {
		case col == 6:
			d.cells++
		case v.Type == spreadsheet.String:
			d.text(v.Text)
		case v.Type == spreadsheet.Bool:
			d.boolean(v.Bool)
		default:
			d.number(col, v.Number)
		}
	}
	return d, nil
}

func streamXLS(data []byte) (digest, error) {
	var d digest
	s, err := biff.OpenStreamBytes(data)
	if err != nil {
		return d, err
	}
	defer s.Close()
	rr, err := s.Rows(0)
	if err != nil {
		return d, err
	}
	defer rr.Close()
	for r, err := range rr.Rows() {
		if err != nil {
			return d, err
		}
		d.row(r)
	}
	return d, nil
}

// row takes a row of a streaming reader of this library.
func (d *digest) row(r *spreadsheet.StreamRow) {
	for i := range r.Cells {
		c := &r.Cells[i]
		col := c.Column - 1
		switch {
		case col == 6:
			d.cells++
		case c.Type == spreadsheet.String:
			d.text(c.Text())
		case c.Type == spreadsheet.Bool:
			d.boolean(c.Bool)
		default:
			d.number(col, c.Number)
		}
	}
}

// near compares the totals of a recalculation.
func near(got, want float64) error {
	if math.Abs(got-want) > 1e-6*math.Abs(want) {
		return fmt.Errorf("got %v, want %v", got, want)
	}
	return nil
}

func checkTotals(k, a int) func(any) error {
	h1, h2, h3 := totals(calcRows, k, a)
	return func(out any) error {
		got := out.([3]float64)
		for i, want := range []float64{h1, h2, h3} {
			if err := near(got[i], want); err != nil {
				return fmt.Errorf("H%d: %w", i+1, err)
			}
		}
		return nil
	}
}

func totalsOurs(wb *spreadsheet.Workbook) (any, error) {
	var t [3]float64
	s := wb.Sheet("Calc")
	for i := range t {
		v, ok := s.Cell("H" + strconv.Itoa(i+1)).Number()
		if !ok {
			return nil, fmt.Errorf("H%d is not a number", i+1)
		}
		t[i] = v
	}
	return t, nil
}

func totalsExcelize(f *excelize.File) (any, error) {
	var t [3]float64
	for i := range t {
		s, err := f.CalcCellValue("Calc", "H"+strconv.Itoa(i+1), excelize.Options{RawCellValue: true})
		if err != nil {
			return nil, err
		}
		if t[i], err = strconv.ParseFloat(s, 64); err != nil {
			return nil, err
		}
	}
	return t, nil
}

func calcCells(f *excelize.File, cells ...string) error {
	for _, c := range cells {
		if _, err := f.CalcCellValue("Calc", c); err != nil {
			return fmt.Errorf("%s: %w", c, err)
		}
	}
	return nil
}

// xlsbWorkbook is the value sheet as an .xlsb. No other writer of the format is
// to hand, so this library writes it, and its readers are checked against the
// values it was made from.
func xlsbWorkbook(tb testing.TB) []byte {
	return cached("xlsb", func() []byte {
		wb, err := spreadsheet.OpenBytes(cached("xlsx-edit", func() []byte { return valueWorkbook(editRows) }))
		if err != nil {
			tb.Fatal(err)
		}
		defer wb.Close()
		var b bytes.Buffer
		if _, err := xlsb.Write(&b, wb); err != nil {
			tb.Fatal(err)
		}
		return b.Bytes()
	})
}

func readXLSB(data []byte) (digest, error) {
	var d digest
	s, err := xlsb.OpenStreamBytes(data)
	if err != nil {
		return d, err
	}
	defer s.Close()
	rr, err := s.Rows(0)
	if err != nil {
		return d, err
	}
	defer rr.Close()
	for r, err := range rr.Rows() {
		if err != nil {
			return d, err
		}
		d.row(r)
	}
	return d, nil
}

func init() {
	addRow("XLSXStreamRead", func(testing.TB) []contender {
		in := cached("xlsx-stream", func() []byte { return valueWorkbook(streamRows) })
		check := same(valueDigest(streamRows).String())
		return []contender{
			{name: "ours", check: check, run: func(any) (any, error) { return readOurs(in) }},
			{name: "excelize", check: check, run: func(any) (any, error) { return readExcelize(in) }},
			{name: "xlsxreader", check: check, run: func(any) (any, error) { return readXlsxreader(in) }},
		}
	})

	addRow("XLSXStreamWrite", func(testing.TB) []contender {
		var buf bytes.Buffer
		values := make([]any, columns)
		check := checkBooks(valueDigest(streamRows))
		writer := func(write func(io.Writer, int, []any) error) func(any) (any, error) {
			return func(any) (any, error) {
				buf.Reset()
				err := write(&buf, streamRows, values)
				return buf.Bytes(), err
			}
		}
		return []contender{
			{name: "ours", check: check, run: writer(writeOurs)},
			{name: "excelize", check: check, run: writer(writeExcelize)},
		}
	})

	addRow("XLSXEdit", func(testing.TB) []contender {
		in := cached("xlsx-edit", func() []byte { return valueWorkbook(editRows) })
		want := valueDigest(editRows)
		want.sum += edited - 0.25
		check := checkBooks(want)
		var buf bytes.Buffer
		return []contender{
			{name: "ours", check: check, run: func(any) (any, error) {
				wb, err := spreadsheet.OpenBytes(in)
				if err != nil {
					return nil, err
				}
				defer wb.Close()
				if err := wb.Sheet("Data").Cell("B2").SetNumber(edited); err != nil {
					return nil, err
				}
				buf.Reset()
				_, err = wb.WriteTo(&buf)
				return buf.Bytes(), err
			}},
			{name: "excelize", check: check, run: func(any) (any, error) {
				f, err := excelize.OpenReader(bytes.NewReader(in))
				if err != nil {
					return nil, err
				}
				defer f.Close()
				if err := f.SetCellValue("Data", "B2", edited); err != nil {
					return nil, err
				}
				buf.Reset()
				err = f.Write(&buf)
				return buf.Bytes(), err
			}},
			{name: "tealeg", check: check, run: func(any) (any, error) {
				f, err := tealeg.OpenBinary(in)
				if err != nil {
					return nil, err
				}
				c, err := f.Sheet["Data"].Cell(1, 1)
				if err != nil {
					return nil, err
				}
				c.SetFloat(edited)
				buf.Reset()
				err = f.Write(&buf)
				return buf.Bytes(), err
			}},
		}
	})

	addRow("XLSRead", func(testing.TB) []contender {
		in := cached("xls", func() []byte { return xlsWorkbook(xlsRows) })
		check := same(valueDigest(xlsRows).String())
		return []contender{
			{name: "ours", check: check, run: func(any) (any, error) {
				wb, _, err := biff.ReadBytes(in)
				if err != nil {
					return nil, err
				}
				defer wb.Close()
				return fromXLS(wb)
			}},
			// Values only, without building the workbook.
			{name: "ours-stream", check: check, run: func(any) (any, error) { return streamXLS(in) }},
			{name: "extrame", check: check, run: func(any) (any, error) {
				wb, err := extrame.OpenReader(bytes.NewReader(in), "utf-8")
				if err != nil {
					return nil, err
				}
				var d digest
				sheet := wb.GetSheet(0)
				for i := 0; i <= int(sheet.MaxRow); i++ {
					r := sheet.Row(i)
					for j := range columns {
						if err := d.field(j, r.Col(j)); err != nil {
							return nil, fmt.Errorf("row %d: %w", i, err)
						}
					}
				}
				return d, nil
			}},
		}
	})

	addRow("RecalcCold", func(testing.TB) []contender {
		in := cached("calc", func() []byte { return calcWorkbook(calcRows) })
		check := checkTotals(1, 1)
		return []contender{
			{name: "ours", check: check,
				setup: func() (any, error) {
					wb, err := spreadsheet.OpenBytes(in)
					if err != nil {
						return nil, err
					}
					// Read the sheet now, so that only calculation is timed.
					wb.Sheet("Calc").Cell("A1")
					wb.Sheet("Table").Cell("A1")
					return wb, nil
				},
				run: func(state any) (any, error) {
					wb := state.(*spreadsheet.Workbook)
					if _, err := wb.Recalculate(); err != nil {
						return nil, err
					}
					return totalsOurs(wb)
				}},
			{name: "excelize", check: check,
				setup: func() (any, error) {
					f, err := excelize.OpenReader(bytes.NewReader(in))
					if err != nil {
						return nil, err
					}
					for _, s := range []string{"Calc", "Table"} {
						if _, err := f.GetCellValue(s, "A1"); err != nil {
							return nil, err
						}
					}
					return f, nil
				},
				run: func(state any) (any, error) {
					f := state.(*excelize.File)
					for i := 1; i <= calcRows; i++ {
						n := strconv.Itoa(i)
						if err := calcCells(f, "C"+n, "D"+n, "E"+n, "F"+n, "G"+n); err != nil {
							return nil, err
						}
					}
					return totalsExcelize(f)
				}},
		}
	})

	// One input changes, and every value that depends on it is brought up to
	// date. excelize keeps no record of what depends on what, so it is told.
	addRow("RecalcIncremental", func(tb testing.TB) []contender {
		in := cached("calc", func() []byte { return calcWorkbook(calcRows) })
		const k = calcRows / 2
		// The value of A(k) alternates, so that each run has work to do.
		check := func(out any) error {
			if err := checkTotals(k, 7)(out); err != nil {
				return checkTotals(k, 9)(out)
			}
			return nil
		}
		var ours *spreadsheet.Workbook
		var theirs *excelize.File
		turn := [2]int{}
		next := func(i int) int {
			turn[i]++
			return 7 + 2*(turn[i]%2)
		}
		return []contender{
			{name: "ours", check: check, run: func(any) (any, error) {
				if ours == nil {
					wb, err := spreadsheet.OpenBytes(in)
					if err != nil {
						return nil, err
					}
					if _, err := wb.Recalculate(); err != nil {
						return nil, err
					}
					ours = wb
				}
				if err := ours.Sheet("Calc").CellAt(k, 1).SetNumber(float64(next(0))); err != nil {
					return nil, err
				}
				if _, err := ours.Recalculate(); err != nil {
					return nil, err
				}
				return totalsOurs(ours)
			}},
			{name: "excelize", check: check, run: func(any) (any, error) {
				if theirs == nil {
					f, err := excelize.OpenReader(bytes.NewReader(in))
					if err != nil {
						return nil, err
					}
					theirs = f
				}
				if err := theirs.SetCellValue("Calc", "A"+strconv.Itoa(k), next(1)); err != nil {
					return nil, err
				}
				n := strconv.Itoa(k)
				cells := []string{"C" + n, "E" + n, "G" + n}
				for i := k; i < k+10; i++ {
					cells = append(cells, "D"+strconv.Itoa(i))
				}
				if err := calcCells(theirs, cells...); err != nil {
					return nil, err
				}
				return totalsExcelize(theirs)
			}},
		}
	})

	addRow("XLSBRead", func(tb testing.TB) []contender {
		in := xlsbWorkbook(tb)
		return []contender{{name: "ours", check: same(valueDigest(editRows).String()),
			run: func(any) (any, error) { return readXLSB(in) }}}
	})

	addRow("XLSBEdit", func(tb testing.TB) []contender {
		in := xlsbWorkbook(tb)
		want := valueDigest(editRows)
		want.sum += edited - 0.25
		return []contender{{name: "ours", check: func(out any) error {
			got, err := readXLSB(out.([]byte))
			if err != nil {
				return err
			}
			return same(want.String())(got)
		}, run: func(any) (any, error) {
			wb, _, err := xlsb.ReadBytes(in)
			if err != nil {
				return nil, err
			}
			defer wb.Close()
			if err := wb.Sheet("Data").Cell("B2").SetNumber(edited); err != nil {
				return nil, err
			}
			var b bytes.Buffer
			_, err = xlsb.Write(&b, wb)
			return b.Bytes(), err
		}}}
	})
}
