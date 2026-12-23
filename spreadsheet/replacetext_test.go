package spreadsheet_test

import (
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/spreadsheet"
)

func ExampleWorkbook_ReplaceText() {
	wb := spreadsheet.New()
	sheet, _ := wb.AddSheet("Notes")
	sheet.Cell("A1").SetString("Acme Ltd")
	report, err := wb.ReplaceText("Acme", "Example")
	fmt.Println(len(report.Items), err)
	fmt.Println(sheet.Cell("A1").Text())
	// Output:
	// 1 <nil>
	// Example Ltd
}

func ExampleValue_AsNumber() {
	wb := spreadsheet.New()
	sheet, _ := wb.AddSheet("Stock")
	sheet.Cell("A1").SetNumber(0)
	sheet.Cell("A2").SetString("none")
	for _, address := range []string{"A1", "A2", "A3"} {
		value := sheet.Cell(address).Value()
		n, isNumber := value.AsNumber()
		text, isText := value.AsText()
		_, isBool := value.AsBool()
		fmt.Printf("%s %v %v %q %v %v\n", address, n, isNumber, text, isText, isBool)
	}
	// Output:
	// A1 0 true "" false false
	// A2 0 false "none" true false
	// A3 0 false "" false false
}

func TestReplaceTextMatchesCase(t *testing.T) {
	wb := spreadsheet.New()
	cell := wb.SheetAt(0).Cell("A1")
	if err := cell.SetString("Acme ACME acme"); err != nil {
		t.Fatal(err)
	}
	if _, err := wb.ReplaceText("Acme", "X"); err != nil {
		t.Fatal(err)
	}
	if got := cell.Text(); got != "X ACME acme" {
		t.Errorf("got %q", got)
	}
}
