package spreadsheet_test

import (
	"fmt"
	"io"

	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func ExampleSheet_SetValues() {
	s := spreadsheet.New().SheetAt(0)
	err := s.SetValues(spreadsheet.Ref{Row: 1, Column: 1}, [][]any{{"Item", "Price"}, {"Tea", 2.5}})
	fmt.Println(s.Cell("B2").DisplayText(), err)
	// Output: 2.5 <nil>
}

func ExampleSheet_RestyleRange() {
	s := spreadsheet.New().SheetAt(0)
	header, _ := spreadsheet.ParseRange("A1:C1")
	err := s.RestyleRange(header, func(st *spreadsheet.Style) { st.Font.Bold = true })
	fmt.Println(s.Cell("C1").Style().Font.Bold, err)
	// Output: true <nil>
}

func ExampleSheet_ClearRange() {
	s := spreadsheet.New().SheetAt(0)
	s.Cell("A1").SetString("gone")
	g, _ := spreadsheet.ParseRange("A1:B9")
	err := s.ClearRange(g)
	fmt.Println(s.NumCells(), err)
	// Output: 0 <nil>
}

func ExampleSheet_SetConditionalPriority() {
	s := spreadsheet.New().SheetAt(0)
	g, _ := spreadsheet.ParseRange("A1:A9")
	rule := spreadsheet.ConditionalRule{Type: "expression", Formulas: []string{"A1>0"}}
	s.AddConditionalFormat([]spreadsheet.Range{g}, rule, rule)
	// The second rule now comes first.
	err := s.SetConditionalPriority(0, 1, 1)
	rules := s.ConditionalFormats()[0].Rules
	fmt.Println(rules[0].Priority, rules[1].Priority, err)
	// Output: 2 1 <nil>
}

func ExampleWorkbook_Modified() {
	w := spreadsheet.New()
	fmt.Println(w.Modified())
	w.SheetAt(0).Cell("A1").SetNumber(1)
	fmt.Println(w.Modified())
	w.WriteTo(io.Discard)
	fmt.Println(w.Modified())
	// Output:
	// false
	// true
	// false
}

func ExampleStyles_Counts() {
	styles := spreadsheet.New().Styles()
	styles.Add(spreadsheet.Style{NumberFormat: "0.000"})
	f, _ := styles.CellFormat(1)
	fmt.Println(styles.Counts().CellFormats, styles.NumberFormats()[f.NumberFormatID])
	// Output: 2 0.000
}

func ExampleStyles_TableStyles() {
	styles := spreadsheet.New().Styles()
	fmt.Println(len(styles.TableStyles()), styles.DefaultTableStyle() == "")
	// Output: 0 true
}

func ExampleWithLocale() {
	de, _ := numfmt.LocaleByName("de-DE")
	w := spreadsheet.New()
	s := w.SheetAt(0)
	s.Cell("A1").SetString("1.234,5")
	s.Cell("B1").SetFormula("A1*2")
	_, err := w.Recalculate(spreadsheet.WithLocale(de))
	n, _ := s.Cell("B1").Number()
	fmt.Println(n, err)
	// Output: 2469 <nil>
}
