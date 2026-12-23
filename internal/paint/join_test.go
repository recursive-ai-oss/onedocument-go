package paint

import (
	"testing"

	"recursiveai.org/go/onedocument/layout"
)

func TestJoin(t *testing.T) {
	a := layout.Rect{X: 10, Y: 20, Width: 30, Height: 8}
	for _, c := range []struct {
		b    layout.Rect
		want layout.Rect
		ok   bool
	}{
		{layout.Rect{X: 40, Y: 20, Width: 5, Height: 8}, layout.Rect{X: 10, Y: 20, Width: 35, Height: 8}, true},
		{layout.Rect{X: 10, Y: 28, Width: 30, Height: 2}, layout.Rect{X: 10, Y: 20, Width: 30, Height: 10}, true},
		{layout.Rect{X: 41, Y: 20, Width: 5, Height: 8}, layout.Rect{}, false}, // a gap
		{layout.Rect{X: 40, Y: 20, Width: 5, Height: 9}, layout.Rect{}, false}, // another height
	} {
		if got, ok := join(a, c.b); got != c.want || ok != c.ok {
			t.Errorf("join(%v, %v) = %v, %v", a, c.b, got, ok)
		}
	}
}
