package calc

import (
	"context"
	"testing"
)

func TestDatabaseCriterion(t *testing.T) {
	c := &Call{e: NewEvaluator(nil), ctx: context.Background()}
	for _, test := range []struct {
		criterion, value string
		want             bool
	}{
		{"App", "Apple", true},
		{"app", "Pineapple", false},
		{"=App", "Apple", false},
		{"=Apple", "apple", true},
		{"A*e", "Apple", true},
		{"A?", "Apple", true},
		{"<>App", "Apple", true},
		{"a~", "a~b", true},
		{"a~*", "a*b", true},
		{"a~*", "ab", false},
		{">b", "cherry", true},
	} {
		cr := c.databaseCriterion(TextValue(test.criterion))
		if got := cr.matches(c, TextValue(test.value)); got != test.want {
			t.Errorf("%q matches %q = %v, want %v", test.criterion, test.value, got, test.want)
		}
	}
}
