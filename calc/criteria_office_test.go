package calc_test

import (
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

// What desktop Excel answers about criteria.
func TestCriteriaAsExcelAnswers(t *testing.T) {
	book := table(row{"a~b"}, row{">"}, row{"x"}, row{strings.Repeat("x", 300)})
	for formula, want := range map[string]string{
		`COUNTIF(A1:A3,">")`:            "0",
		`COUNTIF(A1:A3,"a~b")`:          "1",
		`COUNTIF(A1:A3,"a~~b")`:         "0",
		`COUNTIF(A4,A4)`:                "#VALUE!",
		`COUNTIF(A4,REPT("x",256))`:     "#VALUE!",
		`SUMIF(A1:A3,REPT("x",256))`:    "#VALUE!",
		`REGEXTEST(UNICHAR(1635),"\d")`: "TRUE",
		`REGEXTEST(UNICHAR(233),"\w")`:  "TRUE",
	} {
		if got := evalText(t, book, calc.Cell{Sheet: "Sheet1", Row: 20, Column: 10}, formula); got != want {
			t.Errorf("%s = %s, want %s", formula, got, want)
		}
	}
}
