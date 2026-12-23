package spreadsheet_test

import (
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/spreadsheet"
)

// Each answer is what Excel does with the same edit.
func TestEditsAsExcel(t *testing.T) {
	w := spreadsheet.New()
	s, _ := w.AddSheet("Data")
	for i, v := range []float64{1, 3, 5} {
		s.Cell(fmt.Sprintf("A%d", i+2)).SetNumber(v)
	}
	rng := func(a string) spreadsheet.Range {
		g, err := spreadsheet.ParseRange(a)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	s.AddValidation(spreadsheet.Validation{Ranges: []spreadsheet.Range{rng("D2:D4")}, Type: "whole", Formula1: "1", Formula2: "10"})
	s.AddConditionalFormat([]spreadsheet.Range{rng("E2:E4")}, spreadsheet.ConditionalRule{Type: "cellIs", Operator: "greaterThan", Formulas: []string{"0"}})
	// Inside the range, just below it, and above it.
	s.InsertRows(3, 1)
	s.InsertRows(6, 1)
	s.InsertRows(2, 1)
	check := func(what string, got any, want string) {
		t.Helper()
		if fmt.Sprint(got) != want {
			t.Errorf("%s: %v, want %s", what, got, want)
		}
	}
	check("validation", s.Validations()[0].Ranges, "[D3:D7]")
	check("conditional format", s.ConditionalFormats()[0].Ranges, "[E3:E7]")

	other, _ := w.AddSheet("Other")
	other.Cell("A1").SetFormula("Data!A3")
	other.Cell("A2").SetFormula("SUM(Data!A3:A4)")
	s.DeleteRows(3, 1)
	check("a lost reference", formulaText(other, "A1")+" "+formulaText(other, "A2"), "Data!#REF! SUM(Data!A3:A3)")

	w.DefineName(spreadsheet.DefinedName{Name: "IntoData", Formula: "Data!$A$1:$A$4"})
	w.DefineName(spreadsheet.DefinedName{Name: "Elsewhere", Formula: "Other!$A$1"})
	if _, err := w.CopySheet(s, "Data (2)"); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, n := range w.Names() {
		names = append(names, n.Sheet+":"+n.Name+"="+n.Formula)
	}
	check("names", names, "[:IntoData=Data!$A$1:$A$4 :Elsewhere=Other!$A$1 Data (2):IntoData='Data (2)'!$A$1:$A$4]")

	l, _ := w.AddSheet("Table")
	l.Cell("A1").SetString("Column1")
	l.Cell("B1").SetString("n")
	tb, err := l.AddTable("tb", rng("A1:B2"), spreadsheet.TableOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := tb.Resize(rng("A1:D2")); err != nil {
		t.Fatal(err)
	}
	var columns []string
	for _, c := range tb.Columns() {
		columns = append(columns, c.Name)
	}
	check("columns", columns, "[Column1 n Column2 Column3]")

	u, _ := w.AddSheet("Sheet7")
	u.Cell("A1").SetString("Col")
	u.Cell("B1").SetString("Twice")
	u.Cell("A2").SetNumber(2)
	u.Cell("A3").SetNumber(3)
	ut, err := u.AddTable("ut", rng("A1:B3"), spreadsheet.TableOptions{})
	if err != nil {
		t.Fatal(err)
	}
	u.Cell("B2").SetFormula("ut[[#This Row],[Col]]*2")
	u.Cell("D1").SetFormula("SUM(ut[Col])")
	if err := ut.Remove(); err != nil {
		t.Fatal(err)
	}
	check("unlisted", formulaText(u, "B2")+" "+formulaText(u, "D1"), "Sheet7!$A2*2 SUM(Sheet7!$A$2:$A$3)")

	p, _ := w.AddSheet("Breaks")
	p.Cell("A30").SetNumber(1)
	setup := p.PageSetup()
	setup.RowBreaks = []int{11}
	if err := p.SetPageSetup(setup); err != nil {
		t.Fatal(err)
	}
	before := p.PageSetup().RowBreaks
	p.InsertRows(before[0], 1)
	at := p.PageSetup().RowBreaks[0] - before[0]
	p.InsertRows(5, 1)
	check("page break", []int{at, p.PageSetup().RowBreaks[0] - before[0]}, "[1 2]")

	c, _ := w.AddSheet("Cycle")
	c.Cell("A1").SetNumber(1)
	c.Cell("A2").SetFormula("A1+1")
	c.Cell("A3").SetFormula("A2+1")
	if _, err := w.Recalculate(); err != nil {
		t.Fatal(err)
	}
	c.Cell("A1").SetFormula("A3+1")
	if _, err := w.Recalculate(); err != nil {
		t.Fatal(err)
	}
	value := func(a string) float64 { return c.Cell(a).Value().Number }
	check("cycle", []float64{value("A1"), value("A2"), value("A3")}, "[0 2 3]")

	d, _ := w.AddSheet("What if")
	d.Cell("H1").SetNumber(2)
	d.Cell("B1").SetFormula("H1*10")
	for i := range 3 {
		d.Cell(fmt.Sprintf("A%d", i+2)).SetNumber(float64(i + 1))
	}
	h1, _ := spreadsheet.ParseRef("H1")
	if err := d.Cell("B2").SetDataTableFormula(rng("B2:B4"), spreadsheet.Ref{}, h1); err != nil {
		t.Fatal(err)
	}
	if err := d.InsertRows(1, 1); err != nil {
		t.Fatal(err)
	}
	if f, _ := d.Cell("B3").Formula(); f.ColumnInput.String() != "H2" {
		t.Errorf("the input cell did not move: %v", f.ColumnInput)
	}
	if err := d.DeleteRows(1, 1); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteColumns(8, 1); err != nil {
		t.Fatal(err)
	}
	if f, _ := reopen(t, w).Sheet("What if").Cell("B2").Formula(); f.ColumnInput != (spreadsheet.Ref{}) {
		t.Errorf("the deleted input cell is still named: %v", f.ColumnInput)
	}
	if _, err := w.Recalculate(); err != nil {
		t.Fatal(err)
	}
	check("data table without its input", d.Cell("B2").DisplayText()+" "+d.Cell("B4").DisplayText(), "#REF! #REF!")
}
