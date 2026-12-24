package sheets_test

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/sheets"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// The test font's digit is half an em. At 11 points that is 7 pixels of a
// screen of 96 to the inch and 46 of the printer's 600 dots, so the 64 pixels
// of a default column print as 64*46/7 dots, and the 140 of a column of 20
// characters as 920.
func TestPrintedColumns(t *testing.T) {
	w, s := book(t)
	for _, ref := range []string{"A1", "B1", "C1", "D1"} {
		s.Cell(ref).SetString(ref)
	}
	if err := s.Column(2).SetWidthChars(20); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		scaling int
		first   float64 // the width of column A
	}{{0, 64 * 46 * 0.12 / 7}, {100, 64 * 46 * 0.12 / 7}, {150, 96 * 46 * 0.12 / 11}} {
		page := render(t, w, sheets.WithDisplayScale(c.scaling)).Pages[0]
		a, _ := at(t, page, "A1")
		b, _ := at(t, page, "B1")
		cx, _ := at(t, page, "C1")
		if got, want := b-a, layout.Pt(c.first); got != want {
			t.Errorf("at %d%%: column A is %v points wide, want %v", c.scaling, got.Points(), want.Points())
		}
		if got, want := cx-b, layout.Pt(920*0.12); got != want {
			t.Errorf("at %d%%: column B is %v points wide, want %v", c.scaling, got.Points(), want.Points())
		}
	}
}

// pitch is the height of the first row of a workbook whose normal font is the
// test font itself: its ascent of 0.9 em and descent of 0.3 em, each in whole
// pixels, and two more.
func pitch(t *testing.T, format string, options ...sheets.Option) float64 {
	t.Helper()
	w, s := book(t)
	s.Cell("A1").SetString("one")
	s.Cell("A2").SetString("two")
	if format != "" {
		appendXML(t, s, `<sheetFormatPr `+main+` `+format+`/>`)
	}
	f := layout.NewFonts()
	if err := f.Add(testfont.Build("Calibri")); err != nil {
		t.Fatal(err)
	}
	r, err := sheets.Layout(w, append(options, sheets.WithFonts(f))...)
	if err != nil {
		t.Fatal(err)
	}
	_, one := at(t, r.Pages[0], "one")
	_, two := at(t, r.Pages[0], "two")
	return (two - one).Points()
}

func TestFittedRows(t *testing.T) {
	for _, c := range []struct {
		format  string
		scaling int
		want    float64
	}{
		// 15 pixels to the em: 14 + 5 + 2 = 21, which is 131 dots.
		{"", 0, 131 * 0.12},
		// 22 pixels to the em: 20 + 7 + 2 = 29, which is 121 dots.
		{"", 150, 121 * 0.12},
		// A default height that was not set by hand is fitted anew.
		{`defaultRowHeight="40"`, 0, 131 * 0.12},
		{`defaultRowHeight="40" customHeight="1"`, 0, 40},
		{`defaultRowHeight="40" customHeight="1"`, 150, 40},
	} {
		if got, want := layout.Pt(pitch(t, c.format, sheets.WithDisplayScale(c.scaling))), layout.Pt(c.want); got != want {
			t.Errorf("%q at %d%%: rows %v points apart, want %v", c.format, c.scaling, got.Points(), c.want)
		}
	}
}

func TestBreaksOfFittedSheet(t *testing.T) {
	for _, c := range []struct {
		across, down, pages int
	}{{1, 0, 2}, {0, 1, 2}, {1, 1, 1}, {0, 0, 4}} {
		w, s := book(t)
		for _, ref := range []string{"A1", "D1", "A9", "D9"} {
			s.Cell(ref).SetString(ref)
		}
		setup := s.PageSetup()
		setup.FitToPage, setup.FitToWidth, setup.FitToHeight = true, c.across, c.down
		setup.RowBreaks, setup.ColumnBreaks = []int{5}, []int{2}
		if err := s.SetPageSetup(setup); err != nil {
			t.Fatal(err)
		}
		if got := len(render(t, w).Pages); got != c.pages {
			t.Errorf("fitted %d by %d: %d pages, want %d", c.across, c.down, got, c.pages)
		}
	}
}

func TestFormulaWithoutValuePrints(t *testing.T) {
	w, s := book(t)
	s.Cell("B2").SetFormula("1+1")
	r := render(t, w)
	if len(r.Pages) != 1 || !slices.Equal(texts(r.Pages[0]), []string{"2"}) {
		t.Fatalf("%d pages", len(r.Pages))
	}
	// Left blank, it still has its page.
	w.SetDisplayCalculation(spreadsheet.StoredValuesOnly())
	r = render(t, w)
	if len(r.Pages) != 1 || len(texts(r.Pages[0])) != 0 {
		t.Fatalf("%d pages of stored values", len(r.Pages))
	}
}

func ExampleWithDisplayScale() {
	w := spreadsheet.New()
	s, _ := w.AddSheet("Data")
	// 46 rows of 15 points are more than a page holds; 46 of 14.52 are not.
	for row := 1; row <= 46; row++ {
		s.CellAt(row, 1).SetNumber(float64(row))
	}
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Test")); err != nil {
		fmt.Println(err)
		return
	}
	for _, scaling := range []int{100, 150} {
		r, err := sheets.Layout(w, sheets.WithFonts(fonts), sheets.WithDisplayScale(scaling))
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Printf("at %d%%: %d pages\n", scaling, len(r.Pages))
	}
	// Output:
	// at 100%: 2 pages
	// at 150%: 1 pages
}

// A title repeated on a page is something for it to show.
func TestPageOfTitlesAlone(t *testing.T) {
	w, s := book(t)
	s.Cell("A1").SetString("left")
	s.Cell("L1").SetString("right")
	s.Cell("A60").SetString("low")
	if err := s.SetPrintTitles(1, 1, 0, 0); err != nil {
		t.Fatal(err)
	}
	r := render(t, w)
	// Two pages down by two across; the last holds only the title over column L.
	if len(r.Pages) != 4 || !slices.Equal(texts(r.Pages[3]), []string{"right"}) {
		t.Fatalf("%d pages", len(r.Pages))
	}
}

// A height that a program fitted to its row is fitted anew on a display of
// another scaling; one set by hand stands.
func TestRecordedHeights(t *testing.T) {
	const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	const kind = "application/vnd.openxmlformats-officedocument.spreadsheetml."
	p := opc.New()
	book, err := p.Add("/xl/workbook.xml", kind+"sheet.main+xml", []byte(`<workbook `+main+` xmlns:r="`+rel+`">`+
		`<sheets><sheet name="S" sheetId="1" r:id="rId1"/></sheets></workbook>`))
	if err != nil {
		t.Fatal(err)
	}
	part, err := p.Add("/xl/worksheets/sheet1.xml", kind+"worksheet+xml", []byte(`<worksheet `+main+`><sheetData>`+
		`<row r="1" ht="40"><c r="A1"><v>1</v></c></row><row r="2" ht="40" customHeight="1"><c r="A2"><v>2</v></c></row>`+
		`<row r="3"><c r="A3"><v>3</v></c></row></sheetData></worksheet>`))
	if err != nil {
		t.Fatal(err)
	}
	p.Relationships().Add(rel+"/officeDocument", book)
	rels, err := book.Relationships()
	if err != nil {
		t.Fatal(err)
	}
	rels.Add(rel+"/worksheet", part)
	var data bytes.Buffer
	if _, err := p.WriteTo(&data); err != nil {
		t.Fatal(err)
	}
	w, err := spreadsheet.OpenBytes(data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	// Rows are bottom-aligned, so two baselines are apart by the height of the
	// lower row, and the first is as far down as its own row is high: 40
	// points as recorded, or 121 dots fitted anew.
	var first []layout.Length
	for _, scaling := range []int{100, 150} {
		want := map[int][2]float64{100: {40, 15}, 150: {40, 121 * 0.12}}[scaling]
		page := render(t, w, sheets.WithDisplayScale(scaling)).Pages[0]
		_, one := at(t, page, "1")
		_, two := at(t, page, "2")
		_, three := at(t, page, "3")
		if got := [2]layout.Length{two - one, three - two}; got != [2]layout.Length{layout.Pt(want[0]), layout.Pt(want[1])} {
			t.Errorf("at %d%%: baselines %v apart, want %v", scaling, got, want)
		}
		first = append(first, one)
	}
	if got, want := first[0]-first[1], layout.Pt(40-121*0.12); got != want {
		t.Errorf("the first row is %v higher at 100%% than at 150%%, want %v", got.Points(), want.Points())
	}
}
