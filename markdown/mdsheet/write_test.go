package mdsheet_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/markdown"
	"recursiveai.org/go/onedocument/markdown/mdsheet"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func ExampleWrite() {
	wb := spreadsheet.New()
	sheet := wb.SheetAt(0)
	for cell, v := range map[string]string{"A1": "name", "A2": "a|b"} {
		if err := sheet.Cell(cell).SetString(v); err != nil {
			panic(err)
		}
	}
	if _, err := mdsheet.Write(os.Stdout, wb); err != nil {
		panic(err)
	}
	// Output:
	// ## Sheet1
	//
	// | name |
	// | --- |
	// | a\|b |
}

func TestHiddenSheets(t *testing.T) {
	wb := spreadsheet.New()
	hidden, err := wb.AddSheet("Private")
	if err != nil {
		t.Fatal(err)
	}
	if err := hidden.Cell("A1").SetString("secret"); err != nil {
		t.Fatal(err)
	}
	if err := hidden.SetVisibility(spreadsheet.Hidden); err != nil {
		t.Fatal(err)
	}
	for _, include := range []bool{false, true} {
		var opts []markdown.WriteOption
		if include {
			opts = append(opts, markdown.IncludeHidden())
		}
		var b bytes.Buffer
		loss, err := mdsheet.Write(&b, wb, opts...)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(b.String(), "secret") || strings.Contains(b.String(), "Private"); got != include {
			t.Errorf("include %v: %s", include, b.String())
		}
		reported := false
		for _, l := range loss.Losses() {
			reported = reported || l.Code == "markdown.hidden-sheets"
		}
		if reported == include {
			t.Errorf("include %v: %v", include, loss.Losses())
		}
	}
}
