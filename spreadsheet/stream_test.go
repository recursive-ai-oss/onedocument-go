package spreadsheet_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func number(v float64) spreadsheet.Value {
	return spreadsheet.Value{Type: spreadsheet.Number, Number: v}
}

func text(s string) spreadsheet.Value {
	return spreadsheet.Value{Type: spreadsheet.String, Text: s}
}

// written streams a workbook and opens it.
func written(t testing.TB, write func(*spreadsheet.StreamWriter) error, opts ...spreadsheet.StreamWriterOption) []byte {
	t.Helper()
	var out bytes.Buffer
	sw := spreadsheet.NewStreamWriter(&out, opts...)
	if err := write(sw); err != nil {
		t.Fatal(err)
	}
	if err := sw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func opened(t testing.TB, data []byte) *spreadsheet.Workbook {
	t.Helper()
	w, err := spreadsheet.OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestStreamRoundTrip(t *testing.T) {
	when := time.Date(2023, 3, 15, 18, 0, 0, 0, time.UTC)
	data := written(t, func(sw *spreadsheet.StreamWriter) error {
		sh, err := sw.NewSheet("Data", spreadsheet.SheetOptions{FreezeRows: 1,
			Columns: []spreadsheet.ColumnRun{{Min: 2, Max: 2, WidthChars: 20}}})
		if err != nil {
			return err
		}
		if err := sh.BeginTable(spreadsheet.StreamTable{Name: "Orders", Columns: []string{"a", "b", "c"}}); err != nil {
			return err
		}
		if err := sh.WriteRow(1.5, " x_x0041_ ", when); err != nil {
			return err
		}
		if err := sh.WriteRow(true, spreadsheet.OutCell{Formula: "=A2*2", Value: number(3)}, int64(1)<<60); err != nil {
			return err
		}
		if err := sh.EndTable(); err != nil {
			return err
		}
		if err := sh.Merge(spreadsheet.Cells(spreadsheet.Ref{Row: 8, Column: 1}, spreadsheet.Ref{Row: 9, Column: 2})); err != nil {
			return err
		}
		sh, err = sw.NewSheet("Empty", spreadsheet.SheetOptions{})
		if err != nil {
			return err
		}
		return sh.BeginTable(spreadsheet.StreamTable{Name: "None", Columns: []string{"only"}})
	})
	w := opened(t, data)
	s := w.Sheet("Data")
	if got := s.Cell("B2").Text(); got != " x_x0041_ " {
		t.Errorf("B2 = %q", got)
	}
	if d, ok := s.Cell("C2").Date(); !ok || !d.Equal(when) {
		t.Errorf("C2 = %v %v", d, ok)
	}
	if f, ok := s.Cell("B3").Formula(); !ok || f.Text != "A2*2" {
		t.Errorf("B3 = %+v", f)
	}
	if got := s.Cell("C3").Text(); got != "1152921504606846976" {
		t.Errorf("C3 = %q", got)
	}
	tables := s.Tables()
	if len(tables) != 1 || tables[0].Range().String() != "A1:C3" || len(w.Sheet("Empty").Tables()) != 1 {
		t.Errorf("tables: %v", tables)
	}
	if len(w.Defects()) != 0 {
		t.Error(w.Defects())
	}

	// The stream reads what the model reads, changes in memory included.
	for _, v := range []string{"first", "b"} {
		if err := s.Cell("B1").SetString(v); err != nil {
			t.Fatal(err)
		}
		rs, err := s.Stream(spreadsheet.SelectColumns(2))
		if err != nil {
			t.Fatal(err)
		}
		row, err := rs.Next()
		if err != nil || row.Cells[0].Text() != v {
			t.Fatalf("after setting %q: %v", v, err)
		}
		rs.Close()
	}
	rs, err := s.Stream(spreadsheet.SelectColumns(2))
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var got []string
	for row, err := range rs.Rows() {
		if err != nil {
			t.Fatal(err)
		}
		for i := range row.Cells {
			c := &row.Cells[i]
			got = append(got, fmt.Sprint(c.Ref(), "=", c.Text(), c.Number, string(c.Formula.Text)))
		}
	}
	if want := "B1=b0 B2= x_x0041_ 0 B3=3A2*2"; strings.Join(got, " ") != want {
		t.Errorf("streamed %q", strings.Join(got, " "))
	}
}

// Each limit stops a crafted sheet.
func TestStreamLimits(t *testing.T) {
	deep := strings.Repeat("<x>", 300) + strings.Repeat("</x>", 300)
	for name, c := range map[string]struct {
		cell string
		lim  diag.Limits
	}{
		"depth":   {deep, diag.Limits{MaxXMLDepth: 100}},
		"formula": {"<f>" + strings.Repeat("1", 200) + "</f>", diag.Limits{MaxFormulaLength: 100}},
		"part":    {strings.Repeat("<v>1</v>", 2000), diag.Limits{MaxPartSize: 10_000}},
	} {
		source := spreadsheet.New()
		source.Package().Part("/xl/worksheets/sheet1.xml").SetData([]byte(
			`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row><c>` +
				c.cell + `</c></row></sheetData></worksheet>`))
		var file bytes.Buffer
		if _, err := source.WriteTo(&file); err != nil {
			t.Fatal(err)
		}
		w, err := spreadsheet.OpenBytes(file.Bytes(), spreadsheet.WithLimits(c.lim))
		if err != nil {
			t.Fatal(name, err)
		}
		rs, err := w.SheetAt(0).Stream()
		if err == nil {
			_, err = rs.Next()
			rs.Close()
		}
		if !errors.Is(err, diag.ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestStreamWriterRefuses(t *testing.T) {
	var out bytes.Buffer
	sw := spreadsheet.NewStreamWriter(&out)
	sh, err := sw.NewSheet("S", spreadsheet.SheetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	g := func(s string) spreadsheet.Range { r, _ := spreadsheet.ParseRange(s); return r }
	if err := sh.Merge(g("A1:B2")); err != nil {
		t.Fatal(err)
	}
	_ = sh.BeginRow(spreadsheet.RowFormat{Number: 3})
	_ = sh.Cell(spreadsheet.OutCell{Column: 2, Value: number(1)})
	for name, err := range map[string]error{
		"overlapping merge": sh.Merge(g("B2:C3")),
		"one cell":          sh.Merge(g("D1")),
		"same row":          sh.BeginRow(spreadsheet.RowFormat{Number: 3}),
		"past the grid":     sh.BeginRow(spreadsheet.RowFormat{Number: spreadsheet.MaxRows + 1}),
		"column backwards":  sh.Cell(spreadsheet.OutCell{Column: 2, Value: number(1)}),
		"no style":          sh.Cell(spreadsheet.OutCell{Value: number(1), Style: 9}),
		"bad formula":       sh.Cell(spreadsheet.OutCell{Formula: "1+"}),
		"duplicate sheet":   second(sw.NewSheet("s", spreadsheet.SheetOptions{})),
		"bad name":          second(sw.NewSheet("a/b", spreadsheet.SheetOptions{})),
		"bad table name":    sh.BeginTable(spreadsheet.StreamTable{Name: "A1", Columns: []string{"x"}}),
	} {
		if !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A refusal leaves the writer usable.
	if err := sh.Cell(spreadsheet.OutCell{Value: number(2)}); err != nil {
		t.Fatal(err)
	}
	if err := sw.Close(); err != nil {
		t.Fatal(err)
	}
	if v, _ := opened(t, out.Bytes()).Sheet("S").Cell("C3").Number(); v != 2 {
		t.Errorf("C3 = %v", v)
	}
}

func second[T any](_ T, err error) error { return err }

func numberBook(t testing.TB, rows, cols int) []byte {
	return written(t, func(sw *spreadsheet.StreamWriter) error {
		return numberSheet(sw, rows, cols)
	})
}

func numberSheet(sw *spreadsheet.StreamWriter, rows, cols int) error {
	sh, err := sw.NewSheet("S", spreadsheet.SheetOptions{})
	if err != nil {
		return err
	}
	for r := range rows {
		if err := sh.BeginRow(spreadsheet.RowFormat{}); err != nil {
			return err
		}
		for c := range cols {
			if err := sh.Cell(spreadsheet.OutCell{Value: number(float64(r*1000+c) + 0.5)}); err != nil {
				return err
			}
		}
	}
	return nil
}

func TestStreamReadsNumbersWithoutAllocating(t *testing.T) {
	rs, err := opened(t, numberBook(t, 3000, 20)).SheetAt(0).Stream()
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	for range 100 {
		if _, err := rs.Next(); err != nil {
			t.Fatal(err)
		}
	}
	allocs := testing.AllocsPerRun(2000, func() {
		if _, err := rs.Next(); err != nil {
			t.Fatal(err)
		}
	})
	// The decompressor may allocate now and then; twenty cells a row do not.
	if allocs > 1 {
		t.Errorf("%v allocations per row", allocs)
	}
}

type colour int

func (c colour) MarshalText() ([]byte, error) { return []byte([]string{"red", "green"}[c]), nil }

func (c *colour) UnmarshalText(b []byte) error {
	switch string(b) {
	case "red":
		*c = 0
	case "green":
		*c = 1
	default:
		return errors.New("no such colour")
	}
	return nil
}

type Base struct{ ID int }

type part struct {
	*Base
	Name   string
	Colour *colour
	At     time.Duration
	Made   time.Time `col:"Made on"`
	Count  uint8
}

func TestTypedRows(t *testing.T) {
	green := colour(1)
	want := []part{
		{Base: &Base{7}, Name: "nut", Colour: &green, At: 90 * time.Minute, Made: time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC), Count: 3},
		{Base: &Base{8}, Name: "bolt"},
	}
	path := filepath.Join(t.TempDir(), "parts.xlsx")
	if err := spreadsheet.WriteFile(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := spreadsheet.ReadFile[part](path, spreadsheet.Strict())
	// Strict refuses the empty Made cell of the second row.
	var bind *spreadsheet.BindError
	if !errors.As(err, &bind) || bind.Code != "binding.cell-empty" || bind.Cell() != "E3" {
		t.Fatalf("strict: %v %v", got, err)
	}
	got, err = spreadsheet.ReadFile[part](path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != 7 || *got[0].Colour != green || got[0].At != want[0].At ||
		!got[0].Made.Equal(want[0].Made) || got[1].Colour != nil || got[1].Name != "bolt" {
		t.Errorf("read %+v", got)
	}
}

func TestTypedRowErrors(t *testing.T) {
	data := written(t, func(sw *spreadsheet.StreamWriter) error {
		sh, err := sw.NewSheet("S", spreadsheet.SheetOptions{})
		if err != nil {
			return err
		}
		_ = sh.WriteRow("ID", "Count")
		return sh.WriteRow(text("x"), 300)
	})
	type row struct {
		ID    int
		Count uint8
		Gone  string
	}
	var bind *spreadsheet.BindError
	for _, err := range spreadsheet.RowsOf[row](opened(t, data)) {
		if !errors.As(err, &bind) || bind.Cell() != "A2" || !errors.Is(err, diag.ErrFormat) {
			t.Fatal(err)
		}
	}
	if bind == nil {
		t.Fatal("no error")
	}
	var seen []string
	for v, err := range spreadsheet.RowsOf[row](opened(t, data),
		spreadsheet.Lenient(func(e *spreadsheet.BindError) { seen = append(seen, e.Code+" "+e.Cell()) })) {
		if err != nil || v != (row{}) {
			t.Fatal(v, err)
		}
	}
	want := "binding.column-missing ,binding.cell-unconvertible A2,binding.cell-unconvertible B2"
	if strings.Join(seen, ",") != want {
		t.Errorf("reported %q", seen)
	}
	if _, err := spreadsheet.NewRowBinder[struct{ C chan int }](); err == nil {
		t.Error("a channel was bound")
	}
}

type fakeRows struct{ n int }

func (f *fakeRows) Columns() ([]string, error) { return []string{"id", "name", "none"}, nil }
func (f *fakeRows) Next() bool                 { f.n++; return f.n <= 2 }
func (f *fakeRows) Err() error                 { return nil }

func (f *fakeRows) Scan(dest ...any) error {
	*dest[0].(*any) = int64(f.n)
	*dest[1].(*any) = []byte("n")
	return nil
}

func TestWriteSQL(t *testing.T) {
	data := written(t, func(sw *spreadsheet.StreamWriter) error {
		sh, err := sw.NewSheet("S", spreadsheet.SheetOptions{})
		if err != nil {
			return err
		}
		return sh.WriteSQL(&fakeRows{})
	})
	s := opened(t, data).SheetAt(0)
	if n, _ := s.Cell("A3").Number(); n != 2 || s.Cell("B2").Text() != "n" || s.Cell("C2").Exists() || s.Cell("C1").Text() != "none" {
		t.Error("rows not written")
	}
}

func FuzzStream(f *testing.F) {
	const head = `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`
	for _, s := range []string{
		`<row r="1"><c r="A1" t="s"><v>0</v></c><c t="inlineStr"><is><t>x</t></is></c><c s="9"><f t="shared" si="0">A1</f><v>1</v></c></row>`,
		`<row r="2" s="3" customFormat="1"><c r="B2" t="d"><v>2020-01-02</v></c></row><row r="1"/>`,
		`<row><c r="XFD1"><v>1</v></c><c><v>2</v></c></row>`,
	} {
		f.Add([]byte(head + s + `</sheetData></worksheet>`))
	}
	f.Fuzz(func(t *testing.T, sheet []byte) {
		w := spreadsheet.New()
		// Put the bytes in the place of the only sheet.
		var part = w.Package().Part("/xl/worksheets/sheet1.xml")
		part.SetData(sheet)
		rs, err := w.SheetAt(0).Stream()
		if err != nil {
			return
		}
		defer rs.Close()
		for {
			row, err := rs.Next()
			if err != nil {
				if err != io.EOF && !errors.Is(err, diag.ErrFormat) && !errors.Is(err, diag.ErrLimit) {
					t.Fatalf("%T %v", err, err)
				}
				return
			}
			for i := range row.Cells {
				row.Cells[i].Value()
			}
		}
	})
}

func BenchmarkStreamRead(b *testing.B) {
	data := numberBook(b, 10_000, 20)
	path := filepath.Join(b.TempDir(), "n.xlsx")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		w, err := spreadsheet.OpenFile(path)
		if err != nil {
			b.Fatal(err)
		}
		rs, err := w.SheetAt(0).Stream()
		if err != nil {
			b.Fatal(err)
		}
		cells := 0
		for row, err := range rs.Rows() {
			if err != nil {
				b.Fatal(err)
			}
			cells += len(row.Cells)
		}
		if cells != 200_000 {
			b.Fatal(cells)
		}
		rs.Close()
		w.Close()
	}
}

func BenchmarkStreamWrite(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sw := spreadsheet.NewStreamWriter(io.Discard)
		if err := numberSheet(sw, 10_000, 20); err != nil {
			b.Fatal(err)
		}
		if err := sw.Close(); err != nil {
			b.Fatal(err)
		}
	}
}
