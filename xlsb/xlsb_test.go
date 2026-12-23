package xlsb_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xlsb"
)

func sample(t testing.TB) []byte {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	for row := 1; row <= 300; row++ {
		for _, err := range []error{
			s.CellAt(row, 1).SetNumber(float64(row) / 4),
			s.CellAt(row, 2).SetString("text"),
			s.CellAt(row, 3).SetBool(row%2 == 0),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.Cell("D1").SetFormula("SUM(A1:A3)*2"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	loss, err := xlsb.Write(&out, w)
	if err != nil {
		t.Fatal(err)
	}
	if l := loss.Losses(); len(l) != 0 {
		t.Fatalf("losses: %v", l)
	}
	return out.Bytes()
}

func TestRoundTrip(t *testing.T) {
	data := sample(t)
	w, _, err := xlsb.ReadBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	if d := w.Defects(); len(d) != 0 {
		t.Fatalf("defects: %v", d)
	}
	s := w.SheetAt(0)
	if v := s.Cell("A300").Value(); v.Number != 75 {
		t.Errorf("A300 = %v", v)
	}
	if v := s.Cell("B2").Value(); v.Text != "text" {
		t.Errorf("B2 = %v", v)
	}
	if f, ok := s.Cell("D1").Formula(); !ok || f.Text != "SUM(A1:A3)*2" {
		t.Errorf("D1 = %v", f)
	}
	// Writing an unchanged workbook gives the same file.
	var again bytes.Buffer
	if _, err := xlsb.Write(&again, w); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again.Bytes(), data) {
		t.Error("an unchanged workbook was written differently")
	}
}

func TestFormulaThatCannotBeWritten(t *testing.T) {
	w := spreadsheet.New()
	if err := w.SheetAt(0).Cell("A1").SetFormula("Gone!B2"); err != nil {
		t.Fatal(err)
	}
	loss, err := xlsb.Write(&bytes.Buffer{}, w)
	if err != nil {
		t.Fatal(err)
	}
	if l := loss.Losses(); len(l) != 1 || l[0].Code != "xlsb.formula" {
		t.Errorf("losses: %v", l)
	}
}

// Every cell of an array formula's range has a record that points at the
// formula, those without a value too: Excel cannot open a file that lacks one.
func TestArrayRangeHasEveryCell(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	area, err := spreadsheet.ParseRange("B2:C4")
	if err != nil {
		t.Fatal(err)
	}
	// One other cell of the range has a value; the sheet has none of the rest.
	if err := s.Cell("C3").SetNumber(7); err != nil {
		t.Fatal(err)
	}
	if err := s.Cell("B2").SetArrayFormula(area, "A1:A3*2"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := xlsb.Write(&out, w); err != nil {
		t.Fatal(err)
	}
	pkg, err := opc.OpenBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	data, err := pkg.Part("/xl/worksheets/sheet1.bin").Data()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	row := uint32(0)
	for rec, err := range xlsb.Records(data) {
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case rec.Type == 0: // BrtRowHdr
			row = binary.LittleEndian.Uint32(rec.Data)
		case rec.Type >= 1 && rec.Type <= 11:
			// PtgExp names the first row, and what follows it the column.
			points := bytes.HasSuffix(rec.Data, []byte{5, 0, 0, 0, 1, 1, 0, 0, 0, 4, 0, 0, 0, 1, 0, 0, 0})
			got = append(got, fmt.Sprintf("%c%d %t", 'A'+binary.LittleEndian.Uint32(rec.Data), row+1, points))
		}
	}
	if want := "[B2 true C2 true B3 true C3 true B4 true C4 true]"; fmt.Sprint(got) != want {
		t.Errorf("cells %v, want %s", got, want)
	}
	back, _, err := xlsb.ReadBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if v := back.SheetAt(0).Cell("C2").Value(); v.Type != spreadsheet.Empty {
		t.Errorf("C2 = %v", v)
	}
}

func TestStreamDoesNotAllocatePerCell(t *testing.T) {
	s, err := xlsb.OpenStreamBytes(sample(t))
	if err != nil {
		t.Fatal(err)
	}
	rr, err := s.Rows(0, 1, 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer rr.Close()
	for range 5 { // the first rows hold the formula and size the buffers
		if _, err := rr.Next(); err != nil {
			t.Fatal(err)
		}
	}
	if n := testing.AllocsPerRun(200, func() {
		row, err := rr.Next()
		if err != nil || len(row.Cells) != 3 || row.Cells[1].Text() != "text" {
			t.Fatal(row, err)
		}
	}); n != 0 {
		t.Errorf("%v allocations a row", n)
	}
}

func TestRecords(t *testing.T) {
	b, err := xlsb.AppendRecord(nil, xlsb.Record{Type: 400, Data: make([]byte, 200)})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b[:4], []byte{0x90, 0x03, 0xC8, 0x01}) {
		t.Errorf("header % x", b[:4])
	}
	for _, err := range xlsb.Records(b[:100]) {
		if !errors.Is(err, diag.ErrFormat) {
			t.Errorf("a cut record gave %v", err)
		}
	}
	_, err = xlsb.NewReader(bytes.NewReader(b), xlsb.WithLimits(diag.Limits{MaxPartSize: 100})).Next()
	if !errors.Is(err, diag.ErrLimit) {
		t.Errorf("a record over the limit gave %v", err)
	}
	if _, err := xlsb.AppendRecord(nil, xlsb.Record{Type: xlsb.MaxRecordType + 1}); err == nil {
		t.Error("a type too large was written")
	}
}

// FuzzRead puts arbitrary bytes in place of one binary part of a good file, so
// that the records are reached and not only the container.
func FuzzRead(f *testing.F) {
	seed := sample(f)
	pkg, err := opc.OpenBytes(seed)
	if err != nil {
		f.Fatal(err)
	}
	var names []string
	for p := range pkg.Parts() {
		if data, err := p.Data(); err == nil && strings.HasSuffix(p.Name(), ".bin") {
			f.Add(len(names), data)
			names = append(names, p.Name())
		}
	}
	f.Fuzz(func(t *testing.T, part int, data []byte) {
		watch := time.AfterFunc(10*time.Second, func() { panic("reading took too long") })
		defer watch.Stop()
		pkg, err := opc.OpenBytes(seed)
		if err != nil || part < 0 {
			return
		}
		pkg.Part(names[part%len(names)]).SetData(data)
		var file bytes.Buffer
		if _, err := pkg.WriteTo(&file); err != nil {
			return
		}
		lim := diag.Limits{MaxCells: 10000, MaxPartSize: 1 << 20, MaxTotalSize: 1 << 22}
		if w, _, err := xlsb.ReadBytes(file.Bytes(), xlsb.WithLimits(lim)); err == nil {
			_, _ = xlsb.Write(&bytes.Buffer{}, w, xlsb.WithLimits(lim))
		}
		if s, err := xlsb.OpenStreamBytes(file.Bytes(), xlsb.WithLimits(lim)); err == nil {
			if rr, err := s.Rows(0); err == nil {
				for range rr.Rows() {
				}
				rr.Close()
			}
		}
	})
}

func Example() {
	wb := spreadsheet.New()
	if err := wb.SheetAt(0).Cell("A1").SetNumber(1200); err != nil {
		panic(err)
	}
	var file bytes.Buffer
	if _, err := xlsb.Write(&file, wb); err != nil {
		panic(err)
	}
	back, loss, err := xlsb.ReadBytes(file.Bytes())
	if err != nil {
		panic(err)
	}
	fmt.Println(back.SheetAt(0).Cell("A1").Value().Number, len(loss.Losses()))
	// Output: 1200 0
}

func ExampleStream_Rows() {
	wb := spreadsheet.New()
	if err := wb.SheetAt(0).Cell("B2").SetString("apples"); err != nil {
		panic(err)
	}
	var file bytes.Buffer
	if _, err := xlsb.Write(&file, wb); err != nil {
		panic(err)
	}
	s, err := xlsb.OpenStreamBytes(file.Bytes())
	if err != nil {
		panic(err)
	}
	rows, err := s.Rows(0)
	if err != nil {
		panic(err)
	}
	defer rows.Close()
	for row, err := range rows.Rows() {
		if err != nil {
			panic(err)
		}
		for i := range row.Cells {
			fmt.Println(row.Cells[i].Ref(), row.Cells[i].Text())
		}
	}
	// Output: B2 apples
}
