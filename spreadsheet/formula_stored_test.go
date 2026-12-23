package spreadsheet_test

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/spreadsheet"
)

// Every place that holds a formula stores newer functions with their prefixes
// ([MS-XLSX] 2.2.2) and gives them back without.
func TestNewerFunctionsInEveryPlace(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	area, err := spreadsheet.ParseRange("A1:A3")
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		s.CellAt(1, 4).SetFormula(`"_xlfn."&_xlfn.CONCAT(XLOOKUP(1,A1,B1))`),
		w.DefineName(spreadsheet.DefinedName{Name: "Inc", Formula: "=LAMBDA(x,x+1)"}),
		s.AddValidation(spreadsheet.Validation{Ranges: []spreadsheet.Range{area}, Type: "list", Formula1: "$B$1#"}),
		s.AddConditionalFormat([]spreadsheet.Range{area}, spreadsheet.ConditionalRule{Type: "expression",
			Formulas: []string{"IFS(A1>0,TRUE)"}}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if _, err := w.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var stored strings.Builder
	for _, f := range z.File {
		if f.Name != "xl/workbook.xml" && f.Name != "xl/worksheets/sheet1.xml" {
			continue
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		stored.Write(b)
	}
	for _, want := range []string{
		"_xlfn.CONCAT(_xlfn.XLOOKUP(1,A1,B1))", "_xlfn.LAMBDA(_xlpm.x,_xlpm.x+1)",
		"_xlfn.ANCHORARRAY($B$1)", "_xlfn.IFS(A1&gt;0,TRUE)",
	} {
		if !strings.Contains(stored.String(), want) {
			t.Errorf("the file lacks %s", want)
		}
	}
	f, _ := s.CellAt(1, 4).Formula()
	name, _ := w.LookupName("Inc", "")
	for got, want := range map[string]string{
		f.Text:                      `"_xlfn."&CONCAT(XLOOKUP(1,A1,B1))`,
		name.Formula:                "LAMBDA(x,x+1)",
		s.Validations()[0].Formula1: "$B$1#",
		s.ConditionalFormats()[0].Rules[0].Formulas[0]: "IFS(A1>0,TRUE)",
	} {
		if got != want {
			t.Errorf("read %s, want %s", got, want)
		}
	}
}

// A reference to the cell's own row is stored with the table's name: Excel
// loads it as #REF! without one.
func TestOwnRowReferenceNamesTheTable(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	for _, err := range []error{
		s.Cell("A1").SetString("x"),
		s.Cell("B1").SetString("double"),
		s.Cell("A2").SetNumber(1),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	area, err := spreadsheet.ParseRange("A1:B2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTable("Data", area, spreadsheet.TableOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Cell("B2").SetFormula("[@x]*2+[@[x]]"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := w.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	r, err := z.Open("xl/worksheets/sheet1.xml")
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if want := "<f>Data[[#This Row],[x]]*2+Data[[#This Row],[x]]</f>"; !strings.Contains(string(b), want) {
		t.Errorf("the cell is not stored as %s:\n%s", want, b)
	}
}
