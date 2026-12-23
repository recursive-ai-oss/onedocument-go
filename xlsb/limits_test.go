package xlsb_test

import (
	"bytes"
	"errors"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xlsb"
)

func TestRecordLimits(t *testing.T) {
	b := sample(t)
	for name, lim := range map[string]diag.Limits{"MaxRecordCount": {MaxRecordCount: 2}, "MaxRecordSize": {MaxRecordSize: 1}} {
		var le *diag.LimitError
		if _, _, err := xlsb.ReadBytes(b, xlsb.WithLimits(lim)); !errors.As(err, &le) || le.Limit != name {
			t.Errorf("Read with %s: %v", name, err)
		}
	}
}

// A function passed as a value is a hidden name of the file, whether it was
// typed with its stored prefix or without.
func TestFunctionAsValue(t *testing.T) {
	for _, typed := range []string{"BYROW(A1:B2,_xleta.SUM)", "BYROW(A1:B2,SUM)"} {
		wb := spreadsheet.New()
		s, err := wb.AddSheet("S")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Cell("D1").SetFormula(typed); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		loss, err := xlsb.Write(&out, wb)
		if err != nil || !loss.Lossless() {
			t.Fatal(err, loss)
		}
		back, _, err := xlsb.ReadBytes(out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		f, _ := back.Sheet("S").Cell("D1").Formula()
		if f.Text != "BYROW(A1:B2,SUM)" {
			t.Errorf("%s read back as %q", typed, f.Text)
		}
		for _, n := range back.Names() {
			t.Errorf("a name of the workbook appeared: %v", n)
		}
	}
}

// The bytes Excel stores: a function passed as a value is a name token of the
// value class, and a spill inside a function one of the reference class.
func TestTokenClasses(t *testing.T) {
	for formula, want := range map[string][]byte{
		"BYROW(A1:B2,SUM)": {0x43, 2, 0, 0, 0},
		"SUM(E2#)":         {0x22, 2, 0xFF, 0},
		"ROWS(E2#)":        {0x22, 2, 0xFF, 0},
	} {
		wb := spreadsheet.New()
		if err := wb.SheetAt(0).Cell("D1").SetFormula(formula); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if _, err := xlsb.Write(&out, wb); err != nil {
			t.Fatal(err)
		}
		pkg, err := opc.OpenBytes(out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		data, err := pkg.Part("/xl/worksheets/sheet1.bin").Data()
		if err != nil || !bytes.Contains(data, want) {
			t.Errorf("%s: no % x in the sheet (%v)", formula, want, err)
		}
	}
}
