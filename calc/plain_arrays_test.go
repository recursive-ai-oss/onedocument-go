package calc_test

import (
	"strconv"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

// Under implicit intersection an argument that takes an array gets the whole
// range, and everything written inside it works on whole ranges.
func TestIntersectionKeepsArrayArguments(t *testing.T) {
	g := &grid{}
	for i, a := range []int{1, 1, 2, 5} {
		g.put(plainCell("A", i+1), a)
		g.put(plainCell("B", i+1), 10*(i+1))
		g.put(plainCell("C", i+1), []string{"a", "bb", "ccc", "add"}[i])
	}
	for _, tc := range []struct {
		formula, beside, outside string // in rows 3 and 40
	}{
		{"SUMPRODUCT((A1:A4=1)*B1:B4)", "30", "30"},
		{"SUMPRODUCT(--(A1:A4=1))", "2", "2"},
		{"SUMPRODUCT(COUNTIF(A1:A3,A1:A3))", "5", "5"},
		{"SUMPRODUCT(LEN(C1:C4))", "9", "9"},
		{"SUMPRODUCT((LEFT(C1:C4,1)=\"a\")*B1:B4)", "50", "50"},
		{"SUMPRODUCT(MAX((A1:A4=1)*B1:B4))", "20", "20"},
		{"LOOKUP(2,1/(A1:A4=1),B1:B4)", "20", "20"},
		{"INDEX(B1:B4,MATCH(1,INDEX((A1:A4=2)*(B1:B4=30),0),0))", "30", "30"},
		{"AGGREGATE(14,6,B1:B4/(A1:A4=1),1)", "20", "20"},
		{"SUM(MMULT(A1:B2*1,A3:B4*1))", "1414", "1414"},
		// These take one value unless entered as array formulas.
		{"SUM(A1:A4*B1:B4)", "60", "#VALUE!"},
		{"LEN(C1:C4)", "3", "#VALUE!"},
		{"A1:A4", "2", "#VALUE!"},
		// So do the tests of IF and IFERROR, even inside SUMPRODUCT.
		{"SUMPRODUCT(IF(A1:A4=1,B1:B4,0))", "0", "#VALUE!"},
		{"SUMPRODUCT(IFERROR(A1:A4,0))", "2", "0"},
		{"SUMPRODUCT(CHOOSE(A1:A4,B1:B4,A1:A4))", "9", "#VALUE!"},
		// So are their results, though a range chosen stays whole.
		{"SUMPRODUCT(IF(TRUE,A1:A4*B1:B4))", "60", "#VALUE!"},
		{"SUMPRODUCT(IF(TRUE,A1:A4))", "9", "9"},
		// Some parameters take one value even among arrays.
		{"SUMPRODUCT(VLOOKUP(A1:A4,A1:B4,2,FALSE))", "30", "#VALUE!"},
		{"SUMPRODUCT(VLOOKUP(1,A1:B4,A1:A4*1,FALSE))", "10", "#VALUE!"},
		{"SUMPRODUCT(AGGREGATE(14,6,B1:B4,A1:A4))", "30", "#VALUE!"},
		// The functions that were once an add-in refuse a range.
		{"DEC2BIN(A1:A4)", "#VALUE!", "#VALUE!"},
		{"SUMPRODUCT(--ISEVEN(A1:A4*1))", "1", "1"},
		// A range written where a function reads one value is intersected.
		{"TEXTBEFORE(\"add\",C1:C4)", "#N/A", "#VALUE!"},
		// One value is no list for MATCH.
		{"MATCH(1,(A1:A4=2)*(B1:B4=30),0)", "#N/A", "#VALUE!"},
	} {
		for row, want := range map[int]string{3: tc.beside, 40: tc.outside} {
			at := calc.Cell{Row: row, Column: 8}
			if got := evalText(t, g, at, tc.formula, calc.WithImplicitIntersection()); got != want {
				t.Errorf("%s in row %d = %s, want %s", tc.formula, row, got, want)
			}
		}
	}
}

// LINEST's const can be a cell.
func TestFlagFromACell(t *testing.T) {
	g := &grid{}
	g.put("A1", 1)
	g.put("A2", 2)
	if got := evalText(t, g, calc.Cell{Row: 9, Column: 9}, "SUM(LINEST(A1:A2,A1:A2,A1))"); got != "1" {
		t.Errorf("const from a cell: %s, want 1", got)
	}
}

// Defined names are worked out as arrays whatever the formula that uses them.
func TestIntersectionLeavesNamesWhole(t *testing.T) {
	b := testBook()
	b.names["tens"] = "Sheet1!$A$1:$A$3*10"
	at := calc.Cell{Sheet: "Sheet1", Row: 9, Column: 9}
	if got := evalText(t, b, at, "SUM(tens)", calc.WithImplicitIntersection()); got != "60" {
		t.Errorf("SUM(tens) = %s, want 60", got)
	}
}

func plainCell(column string, row int) string { return column + strconv.Itoa(row) }
