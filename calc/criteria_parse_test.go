package calc_test

import (
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

func ExampleParseCriteria() {
	c := calc.ParseCriteria(calc.TextValue(">=10"))
	fmt.Println(c.Matches(calc.NumberValue(12)), c.Matches(calc.NumberValue(9)), c.Matches(calc.TextValue("12")))
	// Output: true false false
}

func TestCriteria(t *testing.T) {
	for _, c := range []struct {
		want calc.Value
		in   calc.Value
		ok   bool
	}{
		{calc.TextValue("b?k*"), calc.TextValue("Bikes"), true},
		{calc.TextValue("<>north"), calc.TextValue("North"), false},
		{calc.TextValue("3"), calc.TextValue("3"), true},
		{calc.NumberValue(2), calc.NumberValue(2), true},
	} {
		if got := calc.ParseCriteria(c.want).Matches(c.in); got != c.ok {
			t.Errorf("%v against %v: %v", c.want, c.in, got)
		}
	}
	if (calc.Criteria{}).Matches(calc.NumberValue(0)) {
		t.Error("the zero Criteria matched")
	}
}
