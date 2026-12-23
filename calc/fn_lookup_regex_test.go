package calc_test

import (
	"context"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

// Match mode 3 of XMATCH and XLOOKUP reads the lookup value as a regular
// expression.
func TestLookupByRegularExpression(t *testing.T) {
	for text, want := range map[string]string{
		`XMATCH("^b.+y$",{"apple","berry","bay"},3)`:              "2",
		`XMATCH("^b.+y$",{"apple","berry","bay"},3,-1)`:           "3",
		`XLOOKUP("[0-9]{3}",{"a1","b123"},{"no","yes"},"none",3)`: `"yes"`,
		`XLOOKUP("[0-9]{4}",{"a1","b123"},{"no","yes"},"none",3)`: `"none"`,
		`XMATCH("(",{"a","b"},3)`:                                 "#VALUE!",
	} {
		f, err := calc.Parse(text)
		if err != nil {
			t.Fatal(text, err)
		}
		v, err := calc.NewEvaluator(nil).Eval(context.Background(), f, calc.Cell{Row: 1, Column: 1})
		if err != nil || v.String() != want {
			t.Errorf("%s = %v, %v; want %s", text, v, err, want)
		}
	}
}
