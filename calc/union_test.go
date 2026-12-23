package calc_test

import (
	"testing"

	"recursiveai.org/go/onedocument/spreadsheet"
)

func TestUnionAcrossSheets(t *testing.T) {
	wb := spreadsheet.New()
	if _, err := wb.AddSheet("Other"); err != nil {
		t.Fatal(err)
	}
	wb.Sheet("Other").Cell("A1").SetNumber(7)
	s := wb.SheetAt(0)
	s.Cell("A1").SetNumber(2)
	s.Cell("A2").SetNumber(3)
	for formula, want := range map[string]string{"SUM((A1,Other!A1))": "#VALUE!", "SUM((A1,A2))": "5"} {
		if err := s.Cell("C1").SetFormula(formula); err != nil {
			t.Fatal(err)
		}
		if _, err := wb.Recalculate(spreadsheet.Full()); err != nil {
			t.Fatal(err)
		}
		if got := s.Cell("C1").DisplayText(); got != want {
			t.Errorf("%s = %q, want %q", formula, got, want)
		}
	}
}
