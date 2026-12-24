package biff_test

import (
	"bytes"
	"errors"
	"testing"

	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// A few bytes can name a range of any size, and each of its cells needs a
// record.
func TestRangesWiderThanTheSheetAreBounded(t *testing.T) {
	for _, kind := range []string{`t="array"`, `t="dataTable" r1="B1"`} {
		wb := spreadsheet.New()
		if _, err := wb.AddSheet("S"); err != nil {
			t.Fatal(err)
		}
		var saved, edited bytes.Buffer
		if _, err := wb.WriteTo(&saved); err != nil {
			t.Fatal(err)
		}
		pkg, err := opc.OpenBytes(saved.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		pkg.Part("/xl/worksheets/sheet1.xml").SetData([]byte(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` +
			`<row r="1"><c r="A1"><f ` + kind + ` ref="A1:IV65536">1+1</f><v>2</v></c></row></sheetData></worksheet>`))
		if _, err := pkg.WriteTo(&edited); err != nil {
			t.Fatal(err)
		}
		if wb, err = spreadsheet.OpenBytes(edited.Bytes()); err != nil {
			t.Fatal(err)
		}
		var limit *diag.LimitError
		if _, err := biff.Write(&bytes.Buffer{}, wb); !errors.As(err, &limit) || limit.Limit != "MaxCells" {
			t.Errorf("%s: %v", kind, err)
		}
	}
}
