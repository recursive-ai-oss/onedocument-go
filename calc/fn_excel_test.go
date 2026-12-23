package calc_test

import (
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

// Each answer is the one Excel gives.
func TestGroupingAndCriteriaAsExcel(t *testing.T) {
	b := testBook()
	for formula, want := range map[string]string{
		`COLUMNS(SEQUENCE(1,16385))`: "16385",
		`ROWS(SEQUENCE(1048577))`:    "#VALUE!",
		`CUBESETCOUNT("x")`:          "#N/A",
		// Two functions beside two value columns take one each.
		`GROUPBY({"k";"a";"a"},{"y","s";2023,10;2024,20},HSTACK(SUM,COUNT))`: `{"","SUM","COUNT";"k","y","s";"a",4047,2;"Total",4047,2}`,
		// Field headers are read but not shown with one function.
		`GROUPBY({"k";"a"},{"y","s";1,10},SUM)`: `{"a",1,10;"Total",1,10}`,
		// Several column fields share one heading.
		`INDEX(PIVOTBY({"r";"a"},{"p","y";"A",1},{"s";5},SUM,3),1,2)`: `"p, y"`,
	} {
		if got := evalText(t, b, calc.Cell{Sheet: "Sheet1", Row: 40, Column: 7}, formula); got != want {
			t.Errorf("%s = %s, want %s", formula, got, want)
		}
	}
}

func TestCriteriaRulingOutANumber(t *testing.T) {
	for _, c := range []struct {
		criterion string
		want      bool
	}{{"2", true}, {"=2", true}, {"<>2", true}, {"<>3", true}} {
		if got := calc.ParseCriteria(calc.TextValue(c.criterion)).Matches(calc.TextValue("2")); got != c.want {
			t.Errorf("%q on the text 2: %v", c.criterion, got)
		}
	}
}
