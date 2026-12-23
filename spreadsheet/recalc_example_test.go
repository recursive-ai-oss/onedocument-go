package spreadsheet_test

import (
	"context"
	"fmt"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func ExampleWorkbook_Recalculate() {
	wb := spreadsheet.New()
	sheet := wb.Sheet("Sheet1")
	sheet.Cell("A1").SetNumber(1200)
	sheet.Cell("A2").SetNumber(800)
	sheet.Cell("B1").SetFormula("SUM(A1:A2)")
	sheet.Cell("B2").SetFormula("B1*0.2")

	did, err := wb.Recalculate()
	if err != nil {
		fmt.Println(err)
		return
	}
	v, _ := sheet.Cell("B2").Number()
	fmt.Println(did.Evaluated, v)

	sheet.Cell("A2").SetNumber(300)
	did, _ = wb.Recalculate()
	v, _ = sheet.Cell("B2").Number()
	fmt.Println(did.Evaluated, did.Full, v)
	// Output:
	// 2 400
	// 2 false 300
}

func ExampleCell_Evaluate() {
	wb := spreadsheet.New()
	sheet := wb.Sheet("Sheet1")
	sheet.Cell("A1").SetNumber(6)

	v, err := sheet.Cell("B1").Evaluate("A1*7")
	fmt.Println(v.Num(), err, sheet.Cell("B1").Exists())
	// Output: 42 <nil> false
}

func ExampleWorkbook_GoalSeek() {
	wb := spreadsheet.New()
	sheet := wb.Sheet("Sheet1")
	sheet.Cell("A1").SetNumber(10) // units
	sheet.Cell("B1").SetFormula("A1*25-500")

	got, err := wb.GoalSeek(sheet.Cell("B1"), 0, sheet.Cell("A1"), spreadsheet.GoalSeekOptions{})
	fmt.Printf("%v %.0f %v\n", got.Found, got.Input, err)
	// Output: true 20 <nil>
}

func ExampleWorkbook_SetCalculation() {
	wb := spreadsheet.New()
	sheet := wb.Sheet("Sheet1")
	sheet.Cell("A1").SetFormula("A1/2+1") // refers to itself

	did, _ := wb.Recalculate()
	fmt.Println(did.Circular)

	settings := wb.Calculation()
	settings.Iterative = true
	wb.SetCalculation(settings)
	wb.Recalculate()
	v, _ := sheet.Cell("A1").Number()
	fmt.Printf("%.2f\n", v)
	// Output:
	// [[Sheet1!A1]]
	// 2.00
}

func ExampleWorkbook_MarkForRecalculation() {
	wb := spreadsheet.New()
	fmt.Println(wb.NeedsRecalculation())
	wb.MarkForRecalculation()
	fmt.Println(wb.NeedsRecalculation())
	wb.Recalculate()
	fmt.Println(wb.NeedsRecalculation())
	// Output:
	// false
	// true
	// false
}

// A formula may refer to another workbook; nothing is opened unless the caller
// supplies it.
func ExampleWithExternalWorkbooks() {
	wb := spreadsheet.New()
	wb.Sheet("Sheet1").Cell("A1").SetNumber(1)

	open := func(ctx context.Context, target string) (*spreadsheet.Workbook, error) {
		return nil, nil // decline: the values the file keeps are used
	}
	did, err := wb.Recalculate(spreadsheet.WithExternalWorkbooks(open))
	fmt.Println(did.Formulas, len(wb.ExternalLinks()), err)
	// Output: 0 0 <nil>
}

// A function that needs a service keeps the stored result when nothing answers
// it.
func ExampleKeptResult() {
	wb := spreadsheet.New()
	sheet := wb.Sheet("Sheet1")
	sheet.Cell("A1").SetFormula(`WEBSERVICE("https://example.com/rate")`)
	if _, err := wb.Recalculate(spreadsheet.WithServices(fixed{})); err != nil {
		fmt.Println(err)
		return
	}

	did, err := wb.Recalculate(spreadsheet.Full())
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(sheet.Cell("A1").DisplayText(), did.Kept)
	// Output: 1.25 [{Sheet1!A1 WEBSERVICE}]
}

// fixed answers every service with the same number.
type fixed struct{}

func (fixed) Service(calc.Cell, string, []calc.Value) (calc.Value, bool) {
	return calc.NumberValue(1.25), true
}
