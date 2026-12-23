package biff_test

import (
	"bytes"
	"io"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func written(t testing.TB, wb *spreadsheet.Workbook, opts ...biff.Option) []byte {
	var out bytes.Buffer
	if _, err := biff.Write(&out, wb, opts...); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func mixed(t testing.TB) *spreadsheet.Workbook {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	s.Cell("A1").SetString("Ünïcode")
	s.Cell("B1").SetNumber(1.5)
	s.Cell("C1").SetBool(true)
	s.Cell("D1").SetDate(time.Date(2023, 3, 15, 0, 0, 0, 0, time.UTC))
	s.Cell("A3").SetFormula("B1*2")
	s.Cell("B3").SetFormula(`"a"&A1`)
	if _, err := wb.Recalculate(); err != nil {
		t.Fatal(err)
	}
	other, err := wb.AddSheet("Other")
	if err != nil {
		t.Fatal(err)
	}
	other.Cell("C5").SetNumber(7)
	return wb
}

func TestStreamMatchesRead(t *testing.T) {
	for name, opts := range map[string][]biff.Option{
		"plain":     nil,
		"encrypted": {biff.WithPassword("pw")},
		"xor":       {biff.WithPassword("pw"), biff.WithEncryption(officecrypt.WithScheme(officecrypt.XOR))},
	} {
		data := written(t, mixed(t), opts...)
		read, _, err := biff.ReadBytes(data, opts...)
		if err != nil {
			t.Fatal(name, err)
		}
		s, err := biff.OpenStreamBytes(data, opts...)
		if err != nil {
			t.Fatal(name, err)
		}
		if len(s.Sheets()) != 2 {
			t.Fatal(name, s.Sheets())
		}
		for i := range s.Sheets() {
			rows, err := s.Rows(i)
			if err != nil {
				t.Fatal(name, err)
			}
			cells := 0
			for row, err := range rows.Rows() {
				if err != nil {
					t.Fatal(name, err)
				}
				for _, c := range row.Cells {
					cells++
					want := read.SheetAt(i).Cell(c.Ref().String())
					if got := c.Value(); got != want.Value() {
						t.Errorf("%s %v = %v, want %v", name, c.Ref(), got, want.Value())
					}
					if f, ok := want.Formula(); ok != c.HasFormula || string(c.Formula.Text) != f.Text {
						t.Errorf("%s %v formula %q, want %q", name, c.Ref(), c.Formula.Text, f.Text)
					}
					if c.Column == 4 && i == 0 && c.Row == 1 && c.Date.Day() != 15 {
						t.Errorf("%s date %v", name, c.Date)
					}
				}
			}
			if want := []int{6, 1}[i]; cells != want {
				t.Errorf("%s sheet %d: %d cells, want %d", name, i, cells, want)
			}
		}
		if d := s.Defects(); len(d) != 0 {
			t.Error(name, d)
		}
	}
}

func TestStreamDoesNotAllocatePerCell(t *testing.T) {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	for r := 1; r <= 2000; r++ {
		for c := 1; c <= 8; c++ {
			if c%2 == 0 {
				s.CellAt(r, c).SetString("shared")
			} else {
				s.CellAt(r, c).SetNumber(float64(r) + 0.5)
			}
		}
	}
	stream, err := biff.OpenStreamBytes(written(t, wb))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := stream.Rows(0)
	if err != nil {
		t.Fatal(err)
	}
	next := func() {
		if row, err := rows.Next(); err != nil || len(row.Cells) != 8 {
			t.Fatal(err)
		}
	}
	for range 100 {
		next()
	}
	if n := testing.AllocsPerRun(1000, next); n != 0 {
		t.Errorf("%v allocations a row", n)
	}
}

func FuzzStream(f *testing.F) {
	f.Add(written(f, mixed(f)))
	f.Add(file)
	f.Fuzz(func(t *testing.T, data []byte) {
		lim := diag.Limits{MaxTotalSize: 1 << 20, MaxPartSize: 1 << 20, MaxCells: 1 << 14}
		s, err := biff.OpenStreamBytes(data, biff.WithLimits(lim))
		if err != nil {
			return
		}
		for i := range min(len(s.Sheets()), 4) {
			rows, err := s.Rows(i)
			if err != nil {
				continue
			}
			for {
				if _, err := rows.Next(); err != nil {
					if err == io.EOF {
						break
					}
					return
				}
			}
		}
	})
}

// FuzzWrite writes worksheets of any content as binary workbooks, which have
// to read back.
func FuzzWrite(f *testing.F) {
	const head = `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`
	for _, s := range []string{
		`<row r="1"><c r="A1"><f>SUM(#REF!A3,EDATE(B1,1),_xlfn.XLOOKUP(1,B:B,C:C))</f><v>1</v></c></row></sheetData>`,
		`<row r="2"><c r="B2" t="str"><f t="array" ref="B2:B3">IFERROR({1,2},Gone!A1)</f><v>x</v></c></row></sheetData><mergeCells><mergeCell ref="A1:B2"/></mergeCells>`,
	} {
		f.Add([]byte(head + s + `</worksheet>`))
	}
	f.Fuzz(func(t *testing.T, sheet []byte) {
		wb := spreadsheet.New()
		wb.Package().Part("/xl/worksheets/sheet1.xml").SetData(sheet)
		var out bytes.Buffer
		if _, err := biff.Write(&out, wb); err != nil {
			return
		}
		if _, _, err := biff.ReadBytes(out.Bytes()); err != nil {
			t.Fatal(err)
		}
	})
}
