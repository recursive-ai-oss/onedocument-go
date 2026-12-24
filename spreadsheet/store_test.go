package spreadsheet

import "testing"

func TestFindRow(t *testing.T) {
	var s store
	for _, n := range []int{5, 6, 7, 10, 11, 100} {
		s.makeRow(n)
	}
	for n, want := range map[int]struct {
		at    int
		found bool
	}{1: {0, false}, 5: {0, true}, 7: {2, true}, 8: {3, false}, 10: {3, true}, 11: {4, true}, 12: {5, false}, 100: {5, true}, 101: {6, false}} {
		if at, found := s.find(n); at != want.at || found != want.found {
			t.Errorf("row %d: %d %v, want %v", n, at, found, want)
		}
	}
}
