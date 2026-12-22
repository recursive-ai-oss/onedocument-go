package spreadsheet_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func source(t testing.TB) *spreadsheet.Workbook {
	w := spreadsheet.New()
	data := w.Sheet("Sheet1")
	other, err := w.AddSheet("Other")
	must(t, err)
	other.Cell("A1").SetNumber(7)
	data.Cell("A1").SetString("title")
	must(t, data.Cell("A1").SetStyle(spreadsheet.Style{Font: spreadsheet.Font{Name: "Calibri", SizePoints: 11, Bold: true}}))
	data.Cell("B1").SetNumber(45000)
	must(t, data.Cell("B1").SetStyle(spreadsheet.Style{NumberFormat: "yyyy-mm-dd"}))
	must(t, w.DefineName(spreadsheet.DefinedName{Name: "Rate", Formula: "Other!$A$1"}))
	must(t, data.Cell("C1").SetFormula("Other!A1+Rate+Sheet1!B1"))
	return reopen(t, w)
}

func ExampleWorkbook_ImportSheet() {
	from := spreadsheet.New()
	from.Sheet("Sheet1").Cell("A1").SetString("hello")
	to := spreadsheet.New()
	s, _, _ := to.ImportSheet(from.Sheet("Sheet1"), spreadsheet.ImportOptions{})
	fmt.Println(s.Name(), s.Cell("A1").Value().Text)
	// Output: Sheet1 (2) hello
}

func ExampleWorkbook_MoveSheetFrom() {
	from := spreadsheet.New()
	from.AddSheet("Data")
	to := spreadsheet.New()
	to.MoveSheetFrom(from.Sheet("Data"), spreadsheet.ImportOptions{})
	fmt.Println(from.NumSheets(), to.NumSheets())
	// Output: 1 2
}

func ExampleWorkbook_Split() {
	w := spreadsheet.New()
	w.AddSheet("Data")
	pieces, _, _ := w.Split()
	for _, p := range pieces {
		fmt.Println(p.SheetAt(0).Name(), p.NumSheets())
	}
	// Output:
	// Sheet1 1
	// Data 1
}

func TestImportSheet(t *testing.T) {
	from := source(t)
	to := spreadsheet.New()
	must(t, to.SetDateSystem(numfmt.Date1904))
	_, report, err := to.ImportSheet(from.Sheet("Sheet1"), spreadsheet.ImportOptions{Name: "Copy", LinkTarget: "from.xlsx"})
	must(t, err)
	if len(report.Problems) != 0 {
		t.Error(report.Problems)
	}
	got := reopen(t, to)
	s := got.Sheet("Copy")
	if v := s.Cell("A1").Value().Text; v != "title" || !s.Cell("A1").Style().Font.Bold {
		t.Error("A1", v, s.Cell("A1").Style().Font)
	}
	if v := s.Cell("B1").Value().Number; v != 45000-1462 {
		t.Error("B1", v)
	}
	if f, _ := s.Cell("C1").Formula(); f.Text != "[1]Other!A1+Rate+Copy!B1" {
		t.Error("C1", f.Text)
	}
	if d, ok := got.LookupName("Rate", ""); !ok || d.Formula != "[1]Other!$A$1" {
		t.Error("Rate", d)
	}
	links := got.ExternalLinks()
	if len(links) != 1 || links[0].Target != "from.xlsx" || !slices.Equal(links[0].Sheets, []string{"Other"}) || links[0].CachedCells != 1 {
		t.Errorf("links %+v", links)
	}

	// A link the sheet already uses travels with it.
	third := spreadsheet.New()
	_, _, err = third.ImportSheet(s, spreadsheet.ImportOptions{})
	must(t, err)
	again := reopen(t, third)
	if f, _ := again.Sheet("Copy").Cell("C1").Formula(); f.Text != "[1]Other!A1+Rate+Copy!B1" {
		t.Error("C1 again", f.Text)
	}
	if links := again.ExternalLinks(); len(links) != 1 || links[0].Target != "from.xlsx" {
		t.Errorf("links again %+v", links)
	}
}

func TestSplitHoldsOnlyItsOwn(t *testing.T) {
	from := source(t)
	from.Sheet("Other").Cell("B1").SetString("private")
	pieces, _, err := reopen(t, from).Split()
	must(t, err)
	if len(pieces) != 2 {
		t.Fatal(len(pieces))
	}
	for name, content := range entries(t, save(t, pieces[0])) {
		if strings.Contains(content, "private") {
			t.Error(name, "holds a string of the other sheet")
		}
	}
}

func TestMoveReportsReferences(t *testing.T) {
	from := source(t)
	_, report, err := spreadsheet.New().MoveSheetFrom(from.Sheet("Other"), spreadsheet.ImportOptions{})
	must(t, err)
	if len(report.Problems) != 1 || report.Problems[0].Code != "merge.references-left" || from.Sheet("Other") != nil {
		t.Error(report.Problems)
	}
}
