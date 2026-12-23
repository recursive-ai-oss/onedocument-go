package diag

import "testing"

func TestRecursion(t *testing.T) {
	for set, want := range map[int]int{0: 32, 5: 5, 500: 500, 1 << 30: 10_000} {
		if got := (Limits{MaxRecursionDepth: set}).WithDefaults().Recursion(32); got != want {
			t.Errorf("%d: %d, want %d", set, got, want)
		}
	}
}
