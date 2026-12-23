package paint

import (
	"testing"

	"recursiveai.org/go/onerender"
)

// The middle and the quarters of a gradient from black to white and from red
// to blue, as PowerPoint draws them.
func TestBellBlend(t *testing.T) {
	for _, c := range []struct {
		from, to onerender.Color
		at       int // in sixteenths
		want     [3]int
	}{
		{onerender.Color{A: 1}, onerender.Color{R: 1, G: 1, B: 1, A: 1}, 4, [3]int{105, 105, 105}},
		{onerender.Color{A: 1}, onerender.Color{R: 1, G: 1, B: 1, A: 1}, 8, [3]int{186, 186, 186}},
		{onerender.Color{R: 1, A: 1}, onerender.Color{B: 1, A: 1}, 12, [3]int{105, 0, 238}},
	} {
		got := bell(c.from, c.to)[c.at].Color
		for i, v := range [3]float32{got.R, got.G, got.B} {
			if d := int(v*255+0.5) - c.want[i]; d < -2 || d > 2 {
				t.Errorf("stop %d: channel %d is %v, want %d", c.at, i, v*255, c.want[i])
			}
		}
	}
}
