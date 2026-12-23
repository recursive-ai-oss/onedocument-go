package pages

import (
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/layout"
)

// The measures a document is written in.
const (
	twip      = layout.Point / 20
	halfPoint = layout.Point / 2
	eighth    = layout.Point / 8
	emu       = layout.Length(10)
)

// maxTwips bounds any measure taken from a file, some 5,000 inches.
const maxTwips = 1 << 23

func twips(t document.Twips) layout.Length {
	return layout.Length(max(-maxTwips, min(maxTwips, int64(t)))) * twip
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

func scale(l layout.Length, num, den int) layout.Length {
	return layout.Length(mulDiv(int64(l), int64(num), int64(den)))
}
