package calc

import (
	"context"
	"testing"
)

func TestWildcards(t *testing.T) {
	c := &Call{e: NewEvaluator(nil), ctx: context.Background()}
	for _, x := range []struct {
		pattern, text string
		want          bool
	}{
		{"", "", true}, {"", "a", false}, {"*", "", true}, {"a*c", "ABBC", true}, {"a*c", "abcd", false},
		{"*b*", "abc", true}, {"a?c", "ac", false}, {"~*", "*", true}, {"~*", "a", false}, {"a~", "a~", true},
		{"ab*ab", "ab", false}, {"ab*ab", "abab", true}, {"*a*a*", "a", false}, {"??*", "ab", true},
	} {
		if got := matchWildcard(c, x.pattern, x.text); got != x.want {
			t.Errorf("%q ~ %q = %v", x.text, x.pattern, got)
		}
	}
}
