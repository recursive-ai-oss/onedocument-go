package biff_test

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// The criteria of a table's filter are kept with it.
func TestTableFilter(t *testing.T) {
	wb := spreadsheet.New()
	s := wb.Sheet("Sheet1")
	s.CellAt(1, 1).SetString("Item")
	s.CellAt(2, 1).SetString("pen")
	g, _ := spreadsheet.ParseRange("A1:A2")
	if _, err := s.AddTable("Sales", g, spreadsheet.TableOptions{}); err != nil {
		t.Fatal(err)
	}
	var saved bytes.Buffer
	if _, err := wb.WriteTo(&saved); err != nil {
		t.Fatal(err)
	}
	wb, err := spreadsheet.OpenBytes(saved.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	part := wb.Package().Part("/xl/tables/table1.xml")
	data, err := part.Data()
	if err != nil {
		t.Fatal(err)
	}
	part.SetData([]byte(strings.Replace(string(data), `<autoFilter ref="A1:A2"/>`,
		`<autoFilter ref="A1:A2"><filterColumn colId="0"><filters><filter val="pen"/></filters></filterColumn></autoFilter>`, 1)))
	var out bytes.Buffer
	if _, err := biff.Write(&out, wb); err != nil {
		t.Fatal(err)
	}
	back, _, err := biff.Read(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	got, err := back.Package().Part("/xl/tables/table1.xml").Data()
	if err != nil || !strings.Contains(string(got), `val="pen"`) {
		t.Errorf("%s %v", got, err)
	}
}

// tabled is a workbook with a table, for the fuzz corpus.
func tabled(t testing.TB) *spreadsheet.Workbook {
	wb := spreadsheet.New()
	s := wb.Sheet("Sheet1")
	s.CellAt(1, 1).SetString("Item")
	g, _ := spreadsheet.ParseRange("A1:A2")
	if _, err := s.AddTable("Sales", g, spreadsheet.TableOptions{}); err != nil {
		t.Fatal(err)
	}
	return wb
}

func TestTables(t *testing.T) {
	wb := spreadsheet.New()
	s := wb.Sheet("Sheet1")
	for i, row := range [][]any{{"Item", "Price"}, {"pen", 2.0}, {"ink", 5.0}} {
		for j, v := range row {
			c := s.CellAt(i+1, j+1)
			if x, ok := v.(float64); ok {
				c.SetNumber(x)
			} else {
				c.SetString(v.(string))
			}
		}
	}
	g, _ := spreadsheet.ParseRange("A1:B3")
	_, err := s.AddTable("Sales", g, spreadsheet.TableOptions{Style: "TableStyleLight9"})
	if err != nil {
		t.Fatal(err)
	}
	s.CellAt(4, 1).SetString("All")
	s.CellAt(4, 2).SetFormula("SUBTOTAL(109,Sales[Price])")
	s.CellAt(2, 3).SetFormula("Sales[[#This Row],[Price]]*2")
	s.CellAt(6, 1).SetFormula("ROWS(Sales[#All])")

	// Enough columns that the record is continued.
	wide := wb.Sheet("Sheet1")
	names := make([]string, 200)
	for i := range names {
		names[i] = "A long column heading " + strconv.Itoa(i)
		wide.CellAt(10, i+1).SetString(names[i])
	}
	g, _ = spreadsheet.ParseRange("A10:GR12")
	if _, err := wide.AddTable("Wide", g, spreadsheet.TableOptions{}); err != nil {
		t.Fatal(err)
	}

	// A totals row, with a label and a function.
	var saved bytes.Buffer
	if _, err := wb.WriteTo(&saved); err != nil {
		t.Fatal(err)
	}
	if wb, err = spreadsheet.OpenBytes(saved.Bytes()); err != nil {
		t.Fatal(err)
	}
	part := wb.Package().Part("/xl/tables/table1.xml")
	data, err := part.Data()
	if err != nil {
		t.Fatal(err)
	}
	edited := string(data)
	for old, edit := range map[string]string{
		`ref="A1:B3" totalsRowShown="0"`: `ref="A1:B4" totalsRowCount="1"`,
		`name="Item"`:                    `name="Item" totalsRowLabel="All"`,
		`name="Price"`:                   `name="Price" totalsRowFunction="sum"`,
	} {
		if !strings.Contains(edited, old) {
			t.Fatalf("no %s in %s", old, edited)
		}
		edited = strings.Replace(edited, old, edit, 1)
	}
	part.SetData([]byte(edited))
	table := wb.Sheet("Sheet1").Tables()[0]

	var out bytes.Buffer
	loss, err := biff.Write(&out, wb)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range loss.Losses() {
		if l.Code != "xls.table-reference" {
			t.Error("loss", l.Code, l.Message)
		}
	}
	back, _, err := biff.Read(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if d := back.Defects(); len(d) > 0 {
		t.Error(d)
	}
	tables := back.Sheet("Sheet1").Tables()
	if len(tables) != 2 {
		t.Fatal("tables:", len(tables))
	}
	a := tables[0]
	if a.Name() != "Sales" || a.Range().String() != "A1:B4" || a.Style() != "TableStyleLight9" ||
		a.HeaderRows() != 1 || a.TotalsRows() != 1 {
		t.Error(a.Name(), a.Range(), a.Style(), a.HeaderRows(), a.TotalsRows())
	}
	if got, want := a.Columns(), table.Columns(); !slices.Equal(got, want) {
		t.Errorf("columns %+v, want %+v", got, want)
	}
	if got := tables[1].Columns(); len(got) != 200 || got[199].Name != names[199] {
		t.Error("wide table", len(got))
	}
	for at, want := range map[string]string{"B4": "SUBTOTAL(109,$B$2:$B$3)", "C2": "$B2*2", "A6": "ROWS($A$1:$B$4)"} {
		if got, _ := back.Sheet("Sheet1").Cell(at).Formula(); !strings.EqualFold(got.Text, want) {
			t.Errorf("%s = %v, want %v", at, got, want)
		}
	}
}

// A table whose record does not add up is left as its cells, with a defect.
func TestTableDamaged(t *testing.T) {
	file := written(t, tabled(t))
	// The name of the table, then the count of its columns.
	at := bytes.Index(file, []byte("\x05\x00\x00Sales\x01\x00"))
	if at < 0 {
		t.Fatal("no table record")
	}
	file[at+8], file[at+9] = 0xFF, 0xFF
	back, _, err := biff.Read(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(back.Sheet("Sheet1").Tables()); n != 0 || len(back.Defects()) == 0 {
		t.Error(n, back.Defects())
	}
}

func FuzzTables(f *testing.F) {
	f.Add(written(f, tabled(f)))
	f.Fuzz(func(t *testing.T, data []byte) {
		lim := diag.Limits{MaxCells: 1 << 14, MaxPartSize: 1 << 20, MaxTotalSize: 1 << 22, MaxSpinCount: 1000, MaxParts: 100}
		if wb, _, err := biff.Read(bytes.NewReader(data), int64(len(data)), biff.WithLimits(lim)); err == nil {
			for s := range wb.Sheets() {
				s.Tables()
			}
		}
	})
}
