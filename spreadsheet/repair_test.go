package spreadsheet_test

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"slices"
	"testing"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// withSheet returns a workbook whose one sheet holds the given XML.
func withSheet(t *testing.T, inner string) []byte {
	t.Helper()
	w := spreadsheet.New()
	w.Package().Part("/xl/worksheets/sheet1.xml").SetData([]byte(`<worksheet xmlns="` + mainNS + `">` + inner + `</worksheet>`))
	var b bytes.Buffer
	if _, err := w.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func codes(w *spreadsheet.Workbook) []string {
	var out []string
	for _, d := range w.Defects() {
		out = append(out, d.Code)
	}
	return out
}

func TestRepairsAreReported(t *testing.T) {
	for _, c := range []struct{ sheet, code, at, want string }{
		{`<sheetData><row r="1"><c><v>1</v></c></row><row r="0"><c><v>2</v></c></row></sheetData>`, "xlsx.row-index", "A2", "2"},
		{`<sheetData><row r="x"><c><v>2</v></c></row></sheetData>`, "xlsx.row-index", "A1", "2"},
		{`<sheetData><row r="2000000"><c><v>2</v></c></row></sheetData>`, "xlsx.row-index", "A1", "2"},
		{`<sheetData><row r="1"><c r="A7"><v>2</v></c></row></sheetData>`, "xlsx.cell-row-mismatch", "A1", "2"},
		{`<sheetData><row r="1"><c r="A1"><v>1</v></c><c r="A1"><v>2</v></c></row></sheetData>`, "xlsx.cell-duplicate", "A1", "2"},
		{`<sheetData><row r="1"><c r="A1" t="q"><v>5</v></c></row></sheetData>`, "xlsx.cell-type", "A1", "5"},
		{`<sheetData><row r="1"><c r="A1" t="b"><v>yes</v></c></row></sheetData>`, "xlsx.cell-value", "A1", "FALSE"},
		{`<sheetData><row r="1"><c r="A1"><f t="odd">1+1</f><v>2</v></c></row></sheetData>`, "xlsx.formula-type", "A1", "2"},
		{`<sheetData><row r="1"><c r="A1"><f t="shared" si="0"/><v>2</v></c></row></sheetData>`, "xlsx.shared-formula", "A1", "2"},
		{`<sheetData><row r="1" ht="tall"><c r="A1"><v>2</v></c></row></sheetData>`, "xlsx.attribute-value", "A1", "2"},
		{`<sheetData><row r="1"><c r="A1" s="9"><v>2</v></c></row></sheetData>`, "xlsx.style-index", "A1", "2"},
		{`<sheetData><row r="1"><c r="A1"><v>1</v></c></row><junk/></sheetData>`, "xlsx.sheet-data-element", "A1", "1"},
		{`<cols><col min="2" width="20"/></cols><sheetData/>`, "xlsx.column-range", "A1", ""},
		{`<sheetData/><mergeCells count="1"><mergeCell ref="nonsense"/></mergeCells>`, "xlsx.merge-range", "A1", ""},
	} {
		w, err := spreadsheet.OpenBytes(withSheet(t, c.sheet))
		if err != nil {
			t.Fatal(err)
		}
		cell := w.SheetAt(0).Cell(c.at)
		cell.Style()
		if got := cell.DisplayText(); got != c.want {
			t.Errorf("%s: %s = %q, want %q", c.code, c.at, got, c.want)
		}
		if got := codes(w); !slices.Contains(got, c.code) {
			t.Errorf("%s: defects %v", c.code, got)
		}
		// What was repaired is saved in a form that reads cleanly.
		w.SheetAt(0).Cell("Z9").SetNumber(1)
		var b bytes.Buffer
		if _, err := w.WriteTo(&b); err != nil {
			t.Fatal(err)
		}
		again, err := spreadsheet.OpenBytes(b.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		again.SheetAt(0).Cell(c.at).Style()
		// A format that is not there stays named by its cell.
		if got := codes(again); len(got) != 0 && c.code != "xlsx.style-index" {
			t.Errorf("%s: saved file has defects %v", c.code, got)
		}
	}
}

func TestMissingSheetPart(t *testing.T) {
	w := spreadsheet.New()
	if _, err := w.AddSheet("T"); err != nil {
		t.Fatal(err)
	}
	if !w.Package().Remove(w.Sheet("T").Part().Name()) {
		t.Fatal("no part to remove")
	}
	var b bytes.Buffer
	if _, err := w.WriteZipTo(&b); err != nil {
		t.Fatal(err)
	}
	got, err := spreadsheet.OpenBytes(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	s := got.Sheet("T")
	if s.Err() != nil || s.Load() != nil || s.NumCells() != 0 || !slices.Contains(codes(got), "xlsx.sheet-missing") {
		t.Fatalf("sheet: %v, defects %v", s.Load(), codes(got))
	}
	var saved bytes.Buffer
	if _, err := got.WriteTo(&saved); err != nil {
		t.Fatal(err)
	}
	if again, err := spreadsheet.OpenBytes(saved.Bytes()); err != nil || len(again.Defects()) != 0 {
		t.Fatalf("saved file: %v", err)
	}
}

func TestModified(t *testing.T) {
	w := spreadsheet.New()
	check := func(want bool, after string) {
		t.Helper()
		if w.Modified() != want {
			t.Errorf("after %s: Modified = %v", after, !want)
		}
	}
	check(false, "New")
	s := w.SheetAt(0)
	for i := range 2 {
		s.Cell("A1").SetNumber(float64(i))
		check(true, "a value")
		if _, err := w.WriteTo(io.Discard); err != nil {
			t.Fatal(err)
		}
		check(false, "writing")
	}
	if err := w.SaveFile(t.TempDir() + "/a.xlsm"); err != nil {
		t.Fatal(err)
	}
	check(false, "saving as another format")
}

func TestMergeEmptiesCoveredCells(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	if err := s.SetValues(spreadsheet.Ref{Row: 1, Column: 1}, [][]any{{"a", 2}, {true, float32(0.1)}}); err != nil {
		t.Fatal(err)
	}
	if got := s.Cell("B2").Value().Number; got != 0.1 {
		t.Errorf("float32 = %v", got)
	}
	s.RestyleRange(spreadsheet.Range{From: spreadsheet.Ref{Row: 1, Column: 1}, To: spreadsheet.Ref{Row: 2, Column: 2}},
		func(st *spreadsheet.Style) { st.Font.Bold = true })
	g, _ := spreadsheet.ParseRange("A1:B2")
	if err := s.Merge(g); err != nil {
		t.Fatal(err)
	}
	if s.Cell("A1").Text() != "a" || s.Cell("B1").Type() != spreadsheet.Empty || s.Cell("B2").Type() != spreadsheet.Empty || !s.Cell("B2").Style().Font.Bold {
		t.Error("covered cells are not emptied, or lost their format")
	}
	if err := s.ClearRange(g); err != nil || s.NumCells() != 0 || len(s.MergedCells()) != 0 {
		t.Errorf("ClearRange: %v, %d cells", err, s.NumCells())
	}
	if err := s.SetValues(spreadsheet.Ref{Row: 1, Column: 1}, [][]any{{1, struct{}{}}}); err == nil || s.NumCells() != 0 {
		t.Error("a value of another type is written in part")
	}
}

func TestSetConditionalPriority(t *testing.T) {
	s := spreadsheet.New().SheetAt(0)
	g, _ := spreadsheet.ParseRange("A1:A9")
	rule := spreadsheet.ConditionalRule{Type: "expression", Formulas: []string{"A1>0"}}
	s.AddConditionalFormat([]spreadsheet.Range{g}, rule, rule, rule)
	if err := s.SetConditionalPriority(0, 2, 1); err != nil {
		t.Fatal(err)
	}
	var got []int
	for _, r := range s.ConditionalFormats()[0].Rules {
		got = append(got, r.Priority)
	}
	if !slices.Equal(got, []int{2, 3, 1}) {
		t.Errorf("priorities %v", got)
	}
}

func TestPictureNaturalSize(t *testing.T) {
	var img bytes.Buffer
	png.Encode(&img, image.NewGray(image.Rect(0, 0, 4, 2)))
	s := spreadsheet.New().SheetAt(0)
	for _, size := range [][2]drawing.EMU{{0, 0}, {0, 19050}, {38100, 0}} {
		if err := s.AddPicture(spreadsheet.Ref{Row: 1, Column: 1}, spreadsheet.Picture{Data: img.Bytes(), ContentType: "image/png",
			Extension: "png", Width: size[0], Height: size[1]}); err != nil {
			t.Errorf("%v: %v", size, err)
		}
	}
}

func TestRecalculateWithLocale(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	s.Cell("A1").SetString("1.234,5")
	s.Cell("B1").SetFormula(`A1+1`)
	s.Cell("C1").SetFormula(`5/2&""`)
	s.Cell("D1").SetFormula(`(5/2&"")*2`)
	s.Cell("E1").SetFormula(`TEXT("2,5","0.00")`)
	de, _ := numfmt.LocaleByName("de-DE")
	if _, err := w.Recalculate(spreadsheet.WithLocale(de)); err != nil {
		t.Fatal(err)
	}
	for at, want := range map[string]string{"B1": "1235.5", "C1": "2,5", "D1": "5", "E1": "2,50"} {
		if got := s.Cell(at).DisplayText(); got != want {
			t.Errorf("%s = %q, want %q", at, got, want)
		}
	}
}
