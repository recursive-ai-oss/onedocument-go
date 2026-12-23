package spreadsheet_test

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func TestMaxFormulaDepth(t *testing.T) {
	wb := spreadsheet.New()
	s, err := wb.AddSheet("S")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Cell("A1").SetFormula("ABS(ABS(ABS(ABS(ABS(ABS(-1))))))"); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := wb.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	for depth, want := range map[int]string{0: "1", 4: ""} {
		wb, err := spreadsheet.OpenBytes(b.Bytes(), spreadsheet.WithLimits(diag.Limits{MaxFormulaDepth: depth}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := wb.Recalculate(spreadsheet.Full()); err != nil {
			t.Fatal(err)
		}
		if got := wb.Sheet("S").Cell("A1").DisplayText(); got != want {
			t.Errorf("depth %d: A1 = %q, want %q", depth, got, want)
		}
		if reported := len(wb.Defects()) > 0; reported != (depth == 4) {
			t.Errorf("depth %d: defects %v", depth, wb.Defects())
		}
	}
}

func TestMaxRecursionDepth(t *testing.T) {
	wb := spreadsheet.New()
	s, err := wb.AddSheet("S")
	if err != nil {
		t.Fatal(err)
	}
	// A lambda that calls itself ten deep.
	if err := s.Cell("A1").SetFormula("LET(f,LAMBDA(g,n,IF(n=0,0,g(g,n-1))),f(f,10))"); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := wb.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	for depth, want := range map[int]string{0: "0", 3: "#NUM!"} {
		wb, err := spreadsheet.OpenBytes(b.Bytes(), spreadsheet.WithLimits(diag.Limits{MaxRecursionDepth: depth}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := wb.Recalculate(spreadsheet.Full()); err != nil {
			t.Fatal(err)
		}
		if got := wb.Sheet("S").Cell("A1").DisplayText(); got != want {
			t.Errorf("depth %d: A1 = %q, want %q", depth, got, want)
		}
	}
}
