package calc_test

import (
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

// criteriaBook holds, in A1:B8, a column of values of every type next to
// powers of two, so that a sum names the rows that matched.
func criteriaBook() *book {
	b := &book{sheets: []string{"Sheet1"}}
	for i, v := range []any{"apple", "Apricot", "banana", 2, "2", true, "", nil} {
		if v != nil {
			b.put("Sheet1!A"+string(rune('1'+i)), v)
		}
		b.put("Sheet1!B"+string(rune('1'+i)), 1<<i)
	}
	b.put("Sheet1!C1", "<>a*")
	b.put("Sheet1!D1", calc.ErrorNA)
	b.put("Sheet1!D2", calc.ErrorDiv0)
	return b
}

func TestConditionalFunctions(t *testing.T) {
	b := criteriaBook()
	for formula, want := range map[string]string{
		// Text: case, wildcards and operators.
		`SUMIF(A1:A8,"APPLE",B1:B8)`: "1",
		`SUMIF(A1:A8,"a*",B1:B8)`:    "3",
		`SUMIF(A1:A8,"?????",B1:B8)`: "1",
		`SUMIF(A1:A8,"<>a*",B1:B8)`:  "252",
		`SUMIF(A1:A8,C1,B1:B8)`:      "252",
		`SUMIF(A1:A8,">=b",B1:B8)`:   "4",
		`COUNTIF(A1:A8,"<b")`:        "4",
		`SUMIF(A1:A8,"app",B1:B8)`:   "0",
		`COUNTIF(A1:A8,"a~*")`:       "0",
		// Numbers count text that reads as the number, but order does not.
		`SUMIF(A1:A8,2,B1:B8)`:      "24",
		`SUMIF(A1:A8,"=2",B1:B8)`:   "24",
		`SUMIF(A1:A8,"<>2",B1:B8)`:  "247",
		`SUMIF(A1:A8,">1",B1:B8)`:   "8",
		`SUMIF(A1:A8,"TRUE",B1:B8)`: "32",
		`SUMIF(A1:A8,TRUE,B1:B8)`:   "32",
		// Empty text, "=" and "<>".
		`SUMIF(A1:A8,"",B1:B8)`:   "192",
		`SUMIF(A1:A8,"=",B1:B8)`:  "128",
		`SUMIF(A1:A8,"<>",B1:B8)`: "127",
		`COUNTIF(A1:A8,"<>")`:     "7",
		`COUNTIF(A1:A8,"")`:       "2",
		`COUNTBLANK(A1:A8)`:       "2",
		`COUNTBLANK(A:A)`:         "1048570",
		`COUNTIF(A:A,"")`:         "1048570",
		`COUNTIF(A:A,"<>banana")`: "1048575",
		// A blank criterion is 0.
		`COUNTIF(B1:B8,Z1)`: "0",
		// Errors can be looked for, and pass through only where matched.
		`COUNTIF(D1:D3,"#N/A")`:   "1",
		`COUNTIF(D1:D3,D2)`:       "1",
		`SUMIF(B1:B2,">0",D1:D2)`: "#N/A",
		`SUMIF(B1:B2,">1",D1:D2)`: "#DIV/0!",
		`SUMIF(B1:B2,">2",D1:D2)`: "0",
		// Shapes: the sum range of SUMIF takes the size of the tested one.
		`SUMIF(A1:A3,"a*",B1)`:                   "3",
		`SUMIF(A:A,"banana",B:B)`:                "4",
		`SUMIFS(B1:B8,A1:A8,"a*",B1:B8,">1")`:    "2",
		`SUMIFS(B1:B8,A1:A3,"a*")`:               "#VALUE!",
		`COUNTIFS(A1:A8,"a*",B1:B8,">1")`:        "1",
		`COUNTIFS(A1:A8,"",B1:B8,">64")`:         "1",
		`COUNTIFS(A1:A8,"<>x",B1:B8,"<>1")`:      "7",
		`COUNTIFS(A1:A8,"a*",B1:B8)`:             "#VALUE!",
		`AVERAGEIF(B1:B8,">=64")`:                "96",
		`AVERAGEIF(B1:B8,">500")`:                "#DIV/0!",
		`AVERAGEIFS(B1:B8,A1:A8,"a*")`:           "1.5",
		`MAXIFS(B1:B8,A1:A8,"a*")`:               "2",
		`MINIFS(B1:B8,A1:A8,"<>apple")`:          "2",
		`MAXIFS(B1:B8,A1:A8,"zz")`:               "0",
		`SUM(COUNTIF(A1:A8,{"apple","banana"}))`: "2",
		`COUNTIF({1,2},1)`:                       "#VALUE!",
		`COUNTIF(5,1)`:                           "#VALUE!",
	} {
		if got := evalText(t, b, calc.Cell{Sheet: "Sheet1", Row: 20, Column: 6}, formula); got != want {
			t.Errorf("%s = %s, want %s", formula, got, want)
		}
	}
}
