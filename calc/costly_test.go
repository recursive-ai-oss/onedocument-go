package calc_test

import (
	"context"
	"errors"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

// The number of terms of these sums is an argument, and each term is slow, so
// each counts as many steps.
func TestCostlyTermsCountAsManySteps(t *testing.T) {
	for _, text := range []string{
		"CUMIPMT(0.1,100,1000,1,100,0)",
		"CUMPRINC(0.1,100,1000,1,100,0)",
		"HYPGEOM.DIST(100,1000,500,5000,TRUE)",
	} {
		f, err := calc.Parse(text)
		if err != nil {
			t.Fatal(err)
		}
		e := calc.NewEvaluator(formulas{}, calc.WithMaxSteps(1000))
		var limit *calc.LimitError
		if _, err := e.Eval(context.Background(), f, calc.Cell{Sheet: "s", Row: 1, Column: 1}); !errors.As(err, &limit) {
			t.Errorf("%s: %v", text, err)
		}
	}
}
