package spreadsheet_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"testing"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func TestCopySharedFirstCell(t *testing.T) {
	w := sharedBook(t)
	s := w.SheetAt(0)
	must(t, s.CopyRange(rng("B2"), s.Cell("F6")))
	r := reopen(t, w)
	want := maps.Clone(wanted)
	want["F6"] = "E6+$A$1"
	check(t, "sheet", formulas(r.SheetAt(0)), want)
	check(t, "other", formulas(r.SheetAt(1)), otherWanted)
}

func TestMoveSharedFirstCell(t *testing.T) {
	w := sharedBook(t)
	s := w.SheetAt(0)
	must(t, s.MoveRange(rng("B2"), s.Cell("F6")))
	r := reopen(t, w)
	// The moved formula refers to what it did; what referred to B2 follows.
	want := without("B2")
	want["F6"], want["C2"] = "A2+$A$1", "F6+$A$1"
	check(t, "sheet", formulas(r.SheetAt(0)), want)
	check(t, "other", formulas(r.SheetAt(1)), map[string]string{"A1": "Sheet1!F6", "A2": "Sheet1!B3", "A3": "Sheet1!B4"})
}

func TestMoveToAnotherSheet(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	two, err := w.AddSheet("Two")
	must(t, err)
	must(t, s.Cell("A1").SetNumber(1))
	must(t, s.Cell("B1").SetFormula("A1+C1+SUM($A$1:$C$1)"))
	must(t, s.Cell("D1").SetFormula("B1*2"))
	must(t, two.Cell("H1").SetFormula("Sheet1!A1+Two!A5"))
	must(t, w.DefineName(spreadsheet.DefinedName{Name: "Pair", Formula: "Sheet1!$A$1:$B$1"}))
	must(t, s.Merge(rng("A2:B2")))
	must(t, s.SetComment(spreadsheet.Ref{Row: 1, Column: 1}, "Ann", "note"))
	must(t, s.SetHyperlink(spreadsheet.Hyperlink{Range: rng("B1"), URL: "https://example.com/"}))
	must(t, s.AddValidation(spreadsheet.Validation{Ranges: []spreadsheet.Range{rng("B1:B3")}, Type: "custom",
		Formula1: "B1>A1"}))
	must(t, s.MoveRange(rng("A1:B2"), two.Cell("A5")))

	r := reopen(t, w)
	s, two = r.SheetAt(0), r.SheetAt(1)
	f, _ := two.Cell("B5").Formula()
	check(t, "moved formula", f.Text, "A5+Sheet1!C1+SUM(Sheet1!$A$1:$C$1)")
	f, _ = s.Cell("D1").Formula()
	check(t, "dependent", f.Text, "Two!B5*2")
	// H1 reads the cell that moved, and one that was written over.
	f, _ = two.Cell("H1").Formula()
	check(t, "written over", f.Text, "Two!A5+#REF!")
	name, _ := r.LookupName("Pair", "")
	check(t, "name", name.Formula, "Two!$A$5:$B$5")
	check(t, "merged", fmt.Sprint(s.MergedCells(), two.MergedCells()), "[] [A6:B6]")
	check(t, "comments", fmt.Sprint(len(s.Comments()), two.Comments()), "0 [{A5 Ann note}]")
	check(t, "links", fmt.Sprint(len(s.Hyperlinks()), two.Hyperlinks()[0].Range), "0 B5")
	left, arrived := s.Validations(), two.Validations()
	check(t, "validation left", fmt.Sprint(left[0].Ranges, left[0].Formula1), "[B3]B3>A3")
	check(t, "validation arrived", fmt.Sprint(arrived[0].Ranges, arrived[0].Formula1), "[B5:B6]B5>A5")
	check(t, "emptied", s.Cell("A1").Exists(), false)
}

func TestMoveAndCopyRules(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	must(t, s.AddConditionalFormat([]spreadsheet.Range{rng("A1:A4")},
		spreadsheet.ConditionalRule{Type: "expression", Formulas: []string{"A1>$H$1"}}))
	must(t, s.CopyRange(rng("A1:A2"), s.Cell("C1")))
	check(t, "copied", s.ConditionalFormats()[0].Ranges, "[A1:A4 C1:C2]")
	must(t, s.MoveRange(rng("A1:A4"), s.Cell("B1")))
	// The cells that stayed keep their rule; those that moved take it along.
	var got []string
	for _, f := range s.ConditionalFormats() {
		got = append(got, fmt.Sprint(f.Ranges, f.Rules[0].Formulas))
	}
	check(t, "moved", got, []string{"[C1:C2] [C1>$H$1]", "[B1:B4] [B1>$H$1]"})
}

func TestMoveArrayAndRefusals(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	must(t, s.Cell("A1").SetArrayFormula(rng("A1:A3"), "B1:B3*2"))
	must(t, s.Merge(rng("D1:E1")))
	before := save(t, w)
	for name, move := range map[string]func() error{
		"part of an array": func() error { return s.MoveRange(rng("A2"), s.Cell("C1")) },
		"onto an array":    func() error { return s.CopyRange(rng("G1"), s.Cell("A2")) },
		"part of a merge":  func() error { return s.CopyRange(rng("E1"), s.Cell("C3")) },
		"off the sheet":    func() error { return s.MoveRange(rng("A1:A3"), s.Cell("A1048575")) },
	} {
		if err := move(); !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	check(t, "unchanged", string(save(t, w)) == string(before), true)
	// Onto itself, one row down.
	must(t, s.MoveRange(rng("A1:A3"), s.Cell("A2")))
	f, ok := reopen(t, w).SheetAt(0).Cell("A2").Formula()
	check(t, "moved array", fmt.Sprintln(f.Text, f.Range, ok), "B1:B3*2 A2:A4 true\n")
}

// priced is a workbook with a table Items over A1:C3 and formulas using it.
func priced(t *testing.T) *spreadsheet.Workbook {
	t.Helper()
	w := spreadsheet.New()
	s := w.SheetAt(0)
	for i, h := range []string{"Item", "Qty", "Price"} {
		must(t, s.CellAt(1, i+1).SetString(h))
	}
	_, err := s.AddTable("Items", rng("A1:C3"), spreadsheet.TableOptions{})
	must(t, err)
	must(t, s.Cell("E1").SetFormula("SUM(Items[Qty])"))
	must(t, s.Cell("E2").SetFormula("SUM(Items[[Qty]:[Price]])"))
	must(t, s.Cell("E3").SetFormula("ROWS(Items)"))
	must(t, w.DefineName(spreadsheet.DefinedName{Name: "Qtys", Formula: "Items[Qty]"}))
	return w
}

func column(s *spreadsheet.Sheet, cells ...string) []string {
	var out []string
	for _, at := range cells {
		f, _ := s.Cell(at).Formula()
		out = append(out, f.Text)
	}
	return out
}

func TestStructuredReferences(t *testing.T) {
	w := priced(t)
	s := w.SheetAt(0)
	must(t, s.Tables()[0].Rename("Goods"))
	must(t, s.Cell("B1").SetString("Count"))
	check(t, "renamed", column(s, "E1", "E2", "E3"),
		[]string{"SUM(Goods[Count])", "SUM(Goods[[Count]:[Price]])", "ROWS(Goods)"})
	name, _ := w.LookupName("Qtys", "")
	check(t, "name", name.Formula, "Goods[Count]")
	check(t, "column", s.Tables()[0].Columns()[1].Name, "Count")
	if err := s.Cell("B1").SetString("price"); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("a second column of the same name: %v", err)
	}

	must(t, s.DeleteColumns(2, 1))
	check(t, "column deleted", column(s, "D1", "D2", "D3"), []string{"SUM(#REF!)", "SUM(Goods[Price])", "ROWS(Goods)"})
	reopen(t, w)

	w = priced(t)
	s = w.SheetAt(0)
	other, err := w.AddSheet("Other")
	must(t, err)
	must(t, other.Cell("A1").SetFormula("SUM(Items[Qty])"))
	must(t, s.Tables()[0].Remove())
	check(t, "converted", column(s, "E1", "E2", "E3"),
		[]string{"SUM(Sheet1!$B$2:$B$3)", "SUM(Sheet1!$B$2:$C$3)", "ROWS(Sheet1!$A$2:$C$3)"})
	check(t, "from elsewhere", column(other, "A1"), []string{"SUM(Sheet1!$B$2:$B$3)"})
	reopen(t, w)

	w = priced(t)
	other, err = w.AddSheet("Other")
	must(t, err)
	must(t, other.Cell("A1").SetFormula("SUM(Items[Qty])"))
	must(t, w.RemoveSheet(w.SheetAt(0)))
	check(t, "sheet removed", column(other, "A1"), []string{"SUM(#REF!)"})
}

func TestRenameName(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	two, err := w.AddSheet("Two")
	must(t, err)
	must(t, w.DefineName(spreadsheet.DefinedName{Name: "Rate", Formula: "Sheet1!$A$1"}))
	must(t, w.DefineName(spreadsheet.DefinedName{Name: "Rate", Sheet: "Two", Formula: "Two!$A$1"}))
	must(t, w.DefineName(spreadsheet.DefinedName{Name: "Double", Formula: "Rate*2"}))
	must(t, s.Cell("B1").SetFormula("Rate+LET(Rate,1,Rate)"))
	must(t, two.Cell("B1").SetFormula("Rate+Sheet1!A1"))
	must(t, w.RenameName("Rate", "", "Tax"))
	check(t, "global", append(column(s, "B1"), column(two, "B1")...), []string{"Tax+LET(Rate,1,Rate)", "Rate+Sheet1!A1"})
	name, _ := w.LookupName("Double", "")
	check(t, "in a name", name.Formula, "Tax*2")
	must(t, w.RenameName("Rate", "Two", "Local"))
	check(t, "local", column(two, "B1"), []string{"Local+Sheet1!A1"})
	for _, to := range []string{"double", "A1", ""} {
		if err := w.RenameName("Tax", "", to); !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("rename to %q: %v", to, err)
		}
	}
}

func TestThreeDimensionalReferences(t *testing.T) {
	w := spreadsheet.New()
	for _, name := range []string{"Two", "Three", "Four"} {
		_, err := w.AddSheet(name)
		must(t, err)
	}
	total := w.Sheet("Four").Cell("A1")
	must(t, total.SetFormula("SUM(Sheet1:Three!B2)"))
	// Rows of one sheet of the span leave the reference alone.
	must(t, w.Sheet("Two").InsertRows(1, 1))
	check(t, "rows", column(total.Sheet(), "A1"), []string{"SUM(Sheet1:Three!B2)"})
	must(t, w.MoveSheet(w.Sheet("Sheet1"), 3))
	check(t, "first end past the last", column(total.Sheet(), "A1"), []string{"SUM(Two:Three!B2)"})
	must(t, w.Sheet("Three").SetName("Last"))
	check(t, "renamed", column(total.Sheet(), "A1"), []string{"SUM(Two:Last!B2)"})
}

func TestResolver(t *testing.T) {
	w := priced(t)
	s := w.SheetAt(0)
	for i, row := range [][]any{{"nut", 3, 0.5}, {"bolt", 4, 0.75}} {
		must(t, s.CellAt(i+2, 1).SetString(row[0].(string)))
		must(t, s.CellAt(i+2, 2).SetNumber(float64(row[1].(int))))
		must(t, s.CellAt(i+2, 3).SetNumber(row[2].(float64)))
	}
	must(t, s.Cell("G1").SetFormula("SUBTOTAL(9,B2:B3)"))
	must(t, s.Cell("G2").SetArrayFormula(rng("G2:G3"), "B2:B3*2"))
	must(t, s.Column(3).SetWidthChars(12+5.0/7))
	must(t, s.SetView(spreadsheet.View{}))
	eval := calc.NewEvaluator(w.Resolver())
	value := func(text string) string {
		f, err := calc.Parse(text)
		must(t, err)
		v, err := eval.Eval(context.Background(), f, calc.Cell{Sheet: "Sheet1", Row: 10, Column: 1})
		must(t, err)
		return v.String()
	}
	for _, tc := range [][2]string{
		{"SUM(Qtys)", "7"}, {"SUM(Items[Qty])", "7"}, {"VLOOKUP(\"bolt\",A2:C3,3,FALSE)", "0.75"},
		{"SUM(B:B)", "7"}, {"FORMULATEXT(G1)", `"=SUBTOTAL(9,B2:B3)"`}, {"FORMULATEXT(G3)", `"{=B2:B3*2}"`},
		{"SUBTOTAL(9,B1:G1)", "0"}, {"CELL(\"width\",C1)", "{12,FALSE}"}, {"ISREF(Sheet9!A1)", "FALSE"},
	} {
		check(t, tc[0], value(tc[0]), tc[1])
	}
	// What was cached follows edits.
	must(t, s.Row(3).SetHidden(true))
	check(t, "hidden by hand", value("SUBTOTAL(109,B2:B3)"), "3")
	must(t, s.Cell("A3").SetString("screw"))
	check(t, "lookup after an edit", value("VLOOKUP(\"screw\",A2:C3,3,FALSE)"), "0.75")
	must(t, s.Cell("H1").SetNumber(1))
	check(t, "extent", value("COUNT(H:H)"), "1")
	must(t, w.RenameName("Qtys", "", "Counts"))
	check(t, "renamed name", value("SUM(Counts)"), "7")
}

// A lookup over enough cells builds an index, which an edit must drop.
func TestLookupCacheFollowsEdits(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	for r := 1; r <= 500; r++ {
		must(t, s.CellAt(r, 1).SetNumber(float64(r)))
	}
	eval := calc.NewEvaluator(w.Resolver())
	at := func(key int) string {
		f, err := calc.Parse(fmt.Sprintf("MATCH(%d,A1:A500,0)", key))
		must(t, err)
		v, err := eval.Eval(context.Background(), f, calc.Cell{Sheet: "Sheet1", Row: 1, Column: 2})
		must(t, err)
		return v.String()
	}
	for range 3 {
		check(t, "found", at(400), "400")
	}
	must(t, s.Cell("A400").SetNumber(-1))
	must(t, s.Cell("A7").SetNumber(400))
	check(t, "after an edit", at(400), "7")
	for range 3 {
		check(t, "indexed", at(300), "300")
	}
	must(t, s.DeleteRows(1, 5))
	check(t, "after deleting rows", at(300), "295")
}

// Parallel recalculation shares one resolver.
func TestResolverConcurrentReads(t *testing.T) {
	r := reopen(t, priced(t))
	eval := calc.NewEvaluator(r.Resolver())
	f, err := calc.Parse(`ROWS(Items)+SUM(Qtys)+COUNTA(A:A)+LEN(FORMULATEXT(E1))+LEN(CELL("format",A1))`)
	must(t, err)
	done := make(chan string)
	for range 8 {
		go func() {
			v, err := eval.Eval(context.Background(), f, calc.Cell{Sheet: "Sheet1", Row: 9, Column: 9})
			done <- fmt.Sprint(v, err)
		}()
	}
	first := <-done
	for range 7 {
		check(t, "reader", <-done, first)
	}
}
