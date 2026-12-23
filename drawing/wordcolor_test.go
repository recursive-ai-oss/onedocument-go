package drawing_test

import (
	"strconv"
	"testing"

	"recursiveai.org/go/onedocument/drawing"
)

// The values Word writes beside a theme colour with a tint or a shade, for the
// colours of its own themes.
func TestWordThemeValues(t *testing.T) {
	rgb := func(s string) drawing.RGB {
		n, _ := strconv.ParseUint(s, 16, 32)
		return drawing.RGB{R: uint8(n >> 16), G: uint8(n >> 8), B: uint8(n)}
	}
	for _, c := range []struct {
		base   string
		shade  bool
		amount uint8
		want   string
	}{
		{"C0504D", true, 0xBF, "943634"}, // [MS-OI29500] 2.1, 17.3.2.6
		{"4F81BD", true, 0xBF, "365F91"}, {"4F81BD", true, 0x7F, "243F60"},
		{"4472C4", true, 0xBF, "2F5496"}, {"4472C4", true, 0x7F, "1F3763"},
		{"1F497D", false, 0x66, "8DB3E2"}, {"1F497D", false, 0x33, "C6D9F1"},
		{"4F81BD", false, 0x33, "DBE5F1"}, {"4F81BD", false, 0x66, "B8CCE4"}, {"4F81BD", false, 0x99, "95B3D7"},
		{"4472C4", false, 0x33, "D9E2F3"}, {"4472C4", false, 0x66, "B4C6E7"}, {"4472C4", false, 0x99, "8EAADB"},
		{"FFFFFF", true, 0xF2, "F2F2F2"}, {"FFFFFF", true, 0xD9, "D9D9D9"}, {"FFFFFF", true, 0xA6, "A6A6A6"},
		{"000000", false, 0xF2, "0D0D0D"}, {"000000", false, 0xD9, "262626"}, {"000000", false, 0x80, "7F7F7F"},
	} {
		apply := drawing.DocumentTint
		if c.shade {
			apply = drawing.DocumentShade
		}
		got, want := apply(rgb(c.base), c.amount), rgb(c.want)
		off := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
		if off(got.R, want.R) > 1 || off(got.G, want.G) > 1 || off(got.B, want.B) > 1 {
			t.Errorf("%s %v %02X: got %s, want %s", c.base, c.shade, c.amount, got.Hex(), c.want)
		}
	}
}
