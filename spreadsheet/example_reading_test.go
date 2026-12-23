package spreadsheet_test

import (
	"errors"
	"fmt"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func ExampleSheet_ProtectedRanges() {
	w := spreadsheet.New()
	s, _ := w.AddSheet("Budget")
	g, _ := spreadsheet.ParseRange("B2:B9")
	_ = s.AddProtectedRange("inputs", []spreadsheet.Range{g}, "open")
	for _, r := range s.ProtectedRanges() {
		fmt.Println(r.Name, r.Ranges[0], r.HasPassword)
	}
	fmt.Println(errors.Is(s.CheckRangePassword("inputs", "shut"), diag.ErrPassword))
	fmt.Println(s.RemoveProtectedRange("inputs"))
	// Output:
	// inputs B2:B9 true
	// true
	// true
}

func ExampleWorkbook_FileSharing() {
	w := spreadsheet.New()
	_ = w.SetFileSharing(true, "Ann", "write")
	f, _ := w.FileSharing()
	fmt.Println(f.UserName, f.ReadOnlyRecommended, f.HasPassword)
	fmt.Println(w.CheckFileSharingPassword("write"))
	// Output:
	// Ann true true
	// <nil>
}

func ExampleCell_SetDataTableFormula() {
	w := spreadsheet.New()
	s, _ := w.AddSheet("Loan")
	_ = s.Cell("A1").SetNumber(100)     // the input
	_ = s.Cell("C1").SetFormula("A1*2") // the formula tabulated
	_ = s.Cell("B2").SetNumber(5)       // the values tried
	_ = s.Cell("B3").SetNumber(6)
	fill, _ := spreadsheet.ParseRange("C2:C3")
	input, _ := spreadsheet.ParseRef("A1")
	_ = s.Cell("C2").SetDataTableFormula(fill, spreadsheet.Ref{}, input)
	did, _ := w.Recalculate()
	fmt.Println(did.DataTableCells, s.Cell("C2").DisplayText(), s.Cell("C3").DisplayText())
	// Output: 2 10 12
}

func ExampleCell_FormattedText() {
	w := spreadsheet.New()
	s, _ := w.AddSheet("S")
	_ = s.Cell("A1").SetNumber(1234567.891)
	text, _ := s.Cell("A1").FormattedText(numfmt.Options{GeneralWidth: 6})
	fmt.Println(text)
	// Output: 1E+06
}

func ExampleSheet_PageSetup() {
	w := spreadsheet.New()
	s, _ := w.AddSheet("S")
	_ = s.SetPageSetup(spreadsheet.PageSetup{OverThenDown: true, DifferentFirst: true, FirstHeader: "&CCover"})
	p := s.PageSetup()
	fmt.Println(p.OverThenDown, p.DifferentFirst, p.FirstHeader)
	// Output: true true &CCover
}
