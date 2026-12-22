package spreadsheet_test

import (
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/textops"
)

func ExampleWorkbook_Replace() {
	w := spreadsheet.New()
	s, _ := w.AddSheet("Plan")
	s.Cell("A1").SetString("March budget")
	s.Cell("A2").SetFormula(`"March "&A1`)
	report, _ := w.Replace(textops.Query{Find: "march"}, "April", spreadsheet.SearchFormulas())
	f, _ := s.Cell("A2").Formula()
	fmt.Println(len(report.Items), s.Cell("A1").DisplayText(), f.Text)
	// Output: 2 April budget "April "&A1
}

func TestReplaceLeavesBrokenFormula(t *testing.T) {
	w := spreadsheet.New()
	s, _ := w.AddSheet("S")
	s.Cell("A1").SetFormula("SUM(B1)")
	report, err := w.Replace(textops.Query{Find: ")"}, "", spreadsheet.SearchFormulas())
	if err != nil {
		t.Fatal(err)
	}
	f, _ := s.Cell("A1").Formula()
	if f.Text != "SUM(B1)" || len(report.Issues) != 1 || report.Issues[0].Code != textops.IssueFormulaBad {
		t.Errorf("got %q, %v", f.Text, report)
	}
}
