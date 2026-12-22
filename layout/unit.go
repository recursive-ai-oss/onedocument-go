package layout

import (
	"math"

	"recursiveai.org/go/onedocument/document"
)

// Length is a distance or a position in units of 1/127000 of a point, chosen so
// that twips, EMUs, half points and eighths of a point are all whole.
type Length int64

// Point is one typographic point, 1/72 inch.
const Point Length = 127000

const (
	twip      = Point / 20
	halfPoint = Point / 2
	eighth    = Point / 8
	emu       = Length(10)
)

// Points returns the length in points.
func (l Length) Points() float64 { return float64(l) / float64(Point) }

// Pt returns the length nearest to p points. Values beyond a billion points are
// cut off there.
func Pt(p float64) Length {
	if !(p > -1e9) {
		p = -1e9
	}
	if p > 1e9 {
		p = 1e9
	}
	v := float64(p * float64(Point))
	return Length(math.Round(v))
}

// maxTwips bounds any measure taken from a file, some 5,000 inches.
const maxTwips = 1 << 23

func twips(t document.Twips) Length {
	return Length(max(-maxTwips, min(maxTwips, int64(t)))) * twip
}

// mulDiv returns a*b/c rounded to the nearest, half away from zero. c is
// positive.
func mulDiv(a, b, c int64) int64 {
	p := a * b
	if p < 0 {
		return -((-p + c/2) / c)
	}
	return (p + c/2) / c
}

func scale(l Length, num, den int) Length { return Length(mulDiv(int64(l), int64(num), int64(den))) }

// Rect is a rectangle on a page.
type Rect struct{ X, Y, Width, Height Length }
