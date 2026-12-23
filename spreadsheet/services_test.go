package spreadsheet_test

import (
	"slices"
	"testing"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// served answers every service with a number, and STOCKHISTORY with two rows.
type served struct{}

func (served) Service(_ calc.Cell, name string, _ []calc.Value) (calc.Value, bool) {
	if name == "STOCKHISTORY" {
		a := calc.NewArray(2, 1)
		a.Set(0, 0, calc.NumberValue(7))
		a.Set(1, 0, calc.NumberValue(8))
		return calc.ArrayValue(a), true
	}
	return calc.NumberValue(40), true
}

type declines struct{}

func (declines) Service(calc.Cell, string, []calc.Value) (calc.Value, bool) {
	return calc.Value{}, false
}

func TestMissingServiceKeepsValues(t *testing.T) {
	w := spreadsheet.New()
	s, err := w.AddSheet("S")
	must(t, err)
	for at, f := range map[string]string{
		"A1": `WEBSERVICE("http://x")`, "B1": `A1+2`, "C1": `IFERROR(RTD("p","","t"),-1)`,
	} {
		must(t, s.Cell(at).SetFormula(f))
	}
	must(t, s.Cell("D1").SetSpillFormula(span(t, "D1:D2"), `STOCKHISTORY("a",1)`))
	must(t, s.Cell("E1").SetFormula(`SUM(D1:D2)`))
	_, err = w.Recalculate(spreadsheet.WithServices(served{}))
	must(t, err)

	for name, opts := range map[string][]spreadsheet.CalcOption{"none": nil, "declined": {spreadsheet.WithServices(declines{})}} {
		r := reopen(t, w)
		got, err := r.Recalculate(opts...)
		must(t, err)
		want := []spreadsheet.KeptResult{{Cell: "S!A1", Function: "WEBSERVICE"}, {Cell: "S!C1", Function: "RTD"}, {Cell: "S!D1", Function: "STOCKHISTORY"}}
		if !slices.Equal(got.Kept, want) {
			t.Errorf("%s: kept %v, want %v", name, got.Kept, want)
		}
		r = reopen(t, r)
		for at, want := range map[string]float64{"A1": 40, "B1": 42, "C1": 40, "D1": 7, "D2": 8, "E1": 15} {
			if v, _ := r.Sheet("S").Cell(at).Number(); v != want {
				t.Errorf("%s: %s = %v, want %v", name, at, v, want)
			}
		}
	}

	// A formula with no value yet has nothing to keep.
	must(t, s.Cell("F1").SetFormula(`CUBEVALUE("c","m")`))
	got, err := w.Recalculate()
	must(t, err)
	if e := s.Cell("F1").Value().Text; e != "#N/A" {
		t.Errorf("F1 = %q", e)
	}
	for _, k := range got.Kept {
		if k.Cell == "S!F1" {
			t.Error("F1 listed as kept")
		}
	}
}

func TestMissingServiceKeepsDataTable(t *testing.T) {
	w := spreadsheet.New()
	s, err := w.AddSheet("S")
	must(t, err)
	must(t, s.Cell("A1").SetNumber(1))
	must(t, s.Cell("B1").SetFormula(`WEBSERVICE("http://x/"&A1)`))
	must(t, s.Cell("E1").SetFormula(`B1+1`))
	must(t, s.Cell("F1").SetFormula(`A1*3`))
	must(t, s.Cell("D2").SetNumber(5))
	must(t, s.Cell("E2").SetDataTableFormula(span(t, "E2:F2"), spreadsheet.Ref{}, spreadsheet.Ref{Row: 1, Column: 1}))
	_, err = w.Recalculate(spreadsheet.WithServices(served{}))
	must(t, err)
	r := reopen(t, w)
	got, err := r.Recalculate()
	must(t, err)
	if v, _ := r.Sheet("S").Cell("E2").Number(); v != 41 {
		t.Errorf("E2 = %v, want the stored 41", v)
	}
	if v, _ := r.Sheet("S").Cell("F2").Number(); v != 15 {
		t.Errorf("F2 = %v, want 15", v)
	}
	want := []spreadsheet.KeptResult{{Cell: "S!B1", Function: "WEBSERVICE"}, {Cell: "S!E2", Function: "WEBSERVICE"}}
	if !slices.Equal(got.Kept, want) {
		t.Errorf("kept %v, want %v", got.Kept, want)
	}
}

func span(t *testing.T, s string) spreadsheet.Range {
	r, err := spreadsheet.ParseRange(s)
	must(t, err)
	return r
}
