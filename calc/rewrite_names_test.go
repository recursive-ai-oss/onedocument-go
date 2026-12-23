package calc_test

import (
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

func TestAdjustNamesAndTables(t *testing.T) {
	table := calc.Table{Name: "T", Range: calc.Area{Sheet: "Data", Row1: 2, Column1: 2, Row2: 6, Column2: 4},
		HeaderRows: 1, TotalsRows: 1, Columns: []string{"a", "b", "c"}}
	drop := func(gone ...string) calc.Edit {
		return calc.DeleteTableColumns{Table: "T", Columns: table.Columns, Deleted: gone}
	}
	for _, tc := range []struct {
		formula, host string
		edit          calc.Edit
		want          string
	}{
		{"SUM(T[a])+T[[#This Row],[b]]", "S", calc.RenameTable{From: "t", To: "U"}, "SUM(U[a])+U[@b]"},
		{"ROWS(T)+[@a]", "S", calc.RenameTable{From: "T", To: "U"}, "ROWS(U)+[@a]"},
		{"[@a]+T[b]", "Data", calc.RenameTableColumn{Table: "T", From: "a", To: "x", Inside: true}, "[@x]+T[b]"},
		{"[@a]", "Data", calc.RenameTableColumn{Table: "T", From: "a", To: "x"}, "[@a]"},
		{"SUM(T[[a]:[c]])+SUM(T[b])", "S", drop("a"), "SUM(T[[b]:[c]])+SUM(T[b])"},
		{"SUM(T[[a]:[b]])+SUM(T[b])", "S", drop("b"), "SUM(T[a])+SUM(#REF!)"},
		{"ROWS(T)+SUM(T[b])", "S", drop("a", "b", "c"), "ROWS(#REF!)+SUM(#REF!)"},
		{"SUM(T[b])+ROWS(T[#All])+T[#Headers]+T[[#Totals],[c]]", "Data", calc.ConvertTable{Table: table},
			"SUM(Data!$C$3:$C$5)+ROWS(Data!$B$2:$D$6)+Data!$B$2:$D$2+Data!$D$6"},
		{"T[[#This Row],[c]]*2", "S", calc.ConvertTable{Table: table, Row: 4}, "Data!$D4*2"},
		{"Rate*2+LET(Rate,1,Rate)", "S", calc.RenameName{From: "rate", To: "Tax"}, "Tax*2+LET(Rate,1,Rate)"},
		{"Fee(1)+S!Fee", "S", calc.RenameName{Sheet: "S", From: "Fee", To: "Tax"}, "Tax(1)+S!Tax"},
		{"Rate", "Other", calc.RenameName{Sheet: "S", From: "Rate", To: "Tax"}, "Rate"},
		{"Rate", "S", calc.RenameName{From: "Rate", To: "Tax", Shadowed: []string{"s"}}, "Rate"},
		{"SUM(One:Three!A1)", "S", calc.MoveSheet{Sheet: "Three", Before: []string{"One", "Two", "Three"}, After: []string{"Three", "One", "Two"}},
			"SUM(One:Two!A1)"},
		{"SUM(One:Three!A1)", "S", calc.MoveSheet{Sheet: "Two", Before: []string{"One", "Two", "Three"}, After: []string{"Two", "One", "Three"}},
			"SUM(One:Three!A1)"},
	} {
		f, err := calc.Parse(tc.formula)
		if err != nil {
			t.Fatal(err)
		}
		g, _ := f.Adjust(tc.host, tc.edit)
		if got := g.Format(); got != tc.want {
			t.Errorf("%s with %v = %s, want %s", tc.formula, fmt.Sprintf("%T", tc.edit), got, tc.want)
		}
	}
}

func ExampleFormula_Moved() {
	f, _ := calc.Parse("A1+B9")
	// The formula's cell goes with A1:A2 to another sheet.
	moved, _ := f.Moved(calc.MoveCells{From: calc.Area{Sheet: "One", Row1: 1, Column1: 1, Row2: 2, Column2: 1},
		ToSheet: "Two", ToRow: 5, ToColumn: 1})
	fmt.Println(moved.Format())
	// Output: A5+One!B9
}
