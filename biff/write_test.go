package biff_test

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func TestWriteReadsBack(t *testing.T) {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	s.Cell("A1").SetNumber(1.5)
	s.Cell("B1").SetString("Ünïcode")
	s.Cell("C1").SetBool(true)
	s.Cell("D1").SetFormula("A1*2")
	if err := s.SetComment(spreadsheet.Ref{Row: 2, Column: 1}, "Ana", "a note"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := biff.Write(&out, wb, biff.WithPassword("secret")); err != nil {
		t.Fatal(err)
	}
	back, _, err := biff.ReadBytes(out.Bytes(), biff.WithPassword("secret"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"A1", "B1", "C1"} {
		if got, want := back.SheetAt(0).Cell(ref).Value(), s.Cell(ref).Value(); got != want {
			t.Errorf("%s = %v, want %v", ref, got, want)
		}
	}
	if got, _ := back.SheetAt(0).Cell("D1").Formula(); got.Text != "A1*2" {
		t.Errorf("D1 formula %q", got.Text)
	}
	if c := back.SheetAt(0).Comments(); len(c) != 1 || c[0].Text != "a note" || c[0].Author != "Ana" {
		t.Errorf("comments %v", c)
	}
}

func TestWriteKeepsCellsOfDeletedSheets(t *testing.T) {
	const formula = "SUM(#REF!A3,#REF!$B$1:C2)+#REF!"
	wb := spreadsheet.New()
	if err := wb.SheetAt(0).Cell("A1").SetFormula(formula); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := biff.Write(&out, wb); err != nil {
		t.Fatal(err)
	}
	back, _, err := biff.ReadBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := back.SheetAt(0).Cell("A1").Formula(); got.Text != formula {
		t.Errorf("formula %q, want %q", got.Text, formula)
	}
}
