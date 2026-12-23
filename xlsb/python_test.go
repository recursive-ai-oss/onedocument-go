package xlsb_test

import (
	"bytes"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/odf/ods"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xlsb"
)

// A workbook whose D1 calls PY, with or without the part that holds the
// script.
func pythonWorkbook(t *testing.T, script bool) *spreadsheet.Workbook {
	t.Helper()
	w := spreadsheet.New()
	if err := w.SheetAt(0).Cell("D1").SetFormula("1+1"); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := w.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	pkg, err := opc.OpenBytes(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	sheet := pkg.Part("/xl/worksheets/sheet1.xml")
	data, err := sheet.Data()
	if err != nil {
		t.Fatal(err)
	}
	sheet.SetData([]byte(strings.Replace(string(data), "1+1", "_xlfn._xlws.PY(0,0)", 1)))
	if script {
		part, err := pkg.Add("/xl/python.xml", "application/vnd.ms-excel.python+xml",
			[]byte(`<python xmlns="http://schemas.microsoft.com/office/spreadsheetml/2023/python"/>`))
		if err != nil {
			t.Fatal(err)
		}
		rels, err := pkg.MainPart().Relationships()
		if err != nil {
			t.Fatal(err)
		}
		rels.Add("http://schemas.microsoft.com/office/2023/09/relationships/Python", part)
	}
	var out bytes.Buffer
	if _, err := pkg.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	if w, err = spreadsheet.OpenBytes(out.Bytes()); err != nil {
		t.Fatal(err)
	}
	return w
}

// Excel does not open a workbook that calls PY without the script the call
// names. With the script, the formula is written; without it, it is left out
// and reported.
func TestPythonFormula(t *testing.T) {
	for _, script := range []bool{true, false} {
		w := pythonWorkbook(t, script)
		if err := w.SheetAt(0).Cell("E1").SetFormula("PY(0,0)"); (err == nil) != script {
			t.Errorf("script %v: SetFormula: %v", script, err)
		}
		var out bytes.Buffer
		loss, err := xlsb.Write(&out, w)
		if err != nil {
			t.Fatal(err)
		}
		if lost := len(loss.Losses()) != 0; lost == script {
			t.Errorf("script %v: losses: %v", script, loss.Losses())
		}
		r, _, err := xlsb.ReadBytes(out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if f, ok := r.SheetAt(0).Cell("D1").Formula(); ok != script {
			t.Errorf("script %v: D1 has the formula %q", script, f.Text)
		}
		// The script goes with the formula.
		if kept := r.Package().Part("/xl/python.xml") != nil; kept != script {
			t.Errorf("script %v: part kept %v", script, kept)
		}
	}
}

// The older binary format and OpenDocument have no place for the script.
func TestPythonFormulaIsLeftOutWhereItsScriptCannotGo(t *testing.T) {
	w := pythonWorkbook(t, true)
	var old, open bytes.Buffer
	fromOld, err := biff.Write(&old, w)
	if err != nil {
		t.Fatal(err)
	}
	fromOpen, err := ods.Write(&open, w)
	if err != nil {
		t.Fatal(err)
	}
	for format, losses := range map[string]int{"xls": len(fromOld.Losses()), "ods": len(fromOpen.Losses())} {
		if losses == 0 {
			t.Errorf("%s: no loss", format)
		}
	}
	for _, read := range []func([]byte) (*spreadsheet.Workbook, error){
		func(b []byte) (*spreadsheet.Workbook, error) { r, _, err := biff.ReadBytes(b); return r, err },
		func(b []byte) (*spreadsheet.Workbook, error) { r, _, err := ods.ReadBytes(b); return r, err },
	} {
		data := old.Bytes()
		if len(data) == 0 {
			data = open.Bytes()
		}
		old.Reset()
		r, err := read(data)
		if err != nil {
			t.Fatal(err)
		}
		if f, ok := r.SheetAt(0).Cell("D1").Formula(); ok {
			t.Errorf("D1 has the formula %q", f.Text)
		}
	}
}
