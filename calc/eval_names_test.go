package calc_test

import (
	"context"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

// A defined name's relative references are read as far from A1 as the cell is,
// and go around the edges of the sheet.
func TestRelativeDefinedName(t *testing.T) {
	b := &book{sheets: []string{"S"}, names: map[string]string{
		"above": "S!A1048576", // the cell above
		"left":  "S!XFD1",     // the cell to the left
		"block": "SUM(S!A1:B2)+ROW(S!A1)",
		"plus":  "LAMBDA(x, x+S!$A$1+S!A1)",
	}}
	b.set("S", 1, 1, calc.NumberValue(1))
	b.set("S", 2, 3, calc.NumberValue(10))
	b.set("S", 3, 2, calc.NumberValue(100))
	b.set("S", 3, 3, calc.NumberValue(1000))
	e := calc.NewEvaluator(b)
	at := calc.Cell{Sheet: "S", Row: 3, Column: 3}
	for formula, want := range map[string]float64{
		"above":   10,
		"left":    100,
		"block":   1000 + 3, // C3:D4, and row 3
		"plus(5)": 5 + 1 + 1000,
	} {
		f, err := calc.Parse(formula)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 { // the name's own tree must be left as it was
			v, err := e.Eval(context.Background(), f, at)
			if err != nil || v != calc.NumberValue(want) {
				t.Errorf("%s = %v, %v, want %v", formula, v, err, want)
			}
		}
	}
}
