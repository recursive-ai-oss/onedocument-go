package spreadsheet_test

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func ExampleSheet_CopyRange() {
	wb := spreadsheet.New()
	sheet := wb.Sheet("Sheet1")
	sheet.Cell("A1").SetFormula("B1*$C$1")
	block, _ := spreadsheet.ParseRange("A1")
	if err := sheet.CopyRange(block, sheet.Cell("A2")); err != nil {
		panic(err)
	}
	f, _ := sheet.Cell("A2").Formula()
	fmt.Println(f.Text)
	// Output: B2*$C$1
}

func ExampleSheet_MoveRange() {
	wb := spreadsheet.New()
	sheet := wb.Sheet("Sheet1")
	sheet.Cell("A1").SetNumber(5)
	sheet.Cell("B1").SetFormula("A1*2")
	block, _ := spreadsheet.ParseRange("A1")
	if err := sheet.MoveRange(block, sheet.Cell("D4")); err != nil {
		panic(err)
	}
	f, _ := sheet.Cell("B1").Formula()
	fmt.Println(f.Text)
	// Output: D4*2
}

func ExampleWorkbook_RenameName() {
	wb := spreadsheet.New()
	wb.DefineName(spreadsheet.DefinedName{Name: "Rate", Formula: "Sheet1!$A$1"})
	wb.Sheet("Sheet1").Cell("B1").SetFormula("Rate*100")
	if err := wb.RenameName("Rate", "", "Tax"); err != nil {
		panic(err)
	}
	f, _ := wb.Sheet("Sheet1").Cell("B1").Formula()
	fmt.Println(f.Text)
	// Output: Tax*100
}

func ExampleWorkbook_Resolver() {
	wb := spreadsheet.New()
	sheet := wb.Sheet("Sheet1")
	sheet.Cell("A1").SetNumber(2)
	sheet.Cell("A2").SetNumber(3)
	formula, _ := calc.Parse("SUM(A:A)*10")
	value, err := calc.NewEvaluator(wb.Resolver()).Eval(context.Background(), formula, calc.Cell{Sheet: "Sheet1", Row: 1, Column: 2})
	if err != nil {
		panic(err)
	}
	fmt.Println(value)
	// Output: 50
}

func ExampleWorkbook_WriteFlatTo() {
	var out bytes.Buffer
	if _, err := spreadsheet.New().WriteFlatTo(&out); err != nil {
		panic(err)
	}
	fmt.Println(strings.Contains(out.String(), "<pkg:package"))
	// Output: true
}

func ExampleWorkbook_WriteZipTo() {
	var out bytes.Buffer
	if _, err := spreadsheet.New().WriteZipTo(&out); err != nil {
		panic(err)
	}
	fmt.Println(strings.HasPrefix(out.String(), "PK"))
	// Output: true
}

func ExampleWorkbook_Protection() {
	wb := spreadsheet.New()
	wb.Protect("secret", spreadsheet.WorkbookProtection{LockStructure: true})
	p, ok := wb.Protection()
	fmt.Println(ok, p.LockStructure, p.HasPassword)
	// Output: true true true
}

func ExampleSheet_HasPassword() {
	sheet := spreadsheet.New().Sheet("Sheet1")
	sheet.Protect("secret", spreadsheet.Protection{Sort: true})
	fmt.Println(sheet.HasPassword())
	// Output: true
}
