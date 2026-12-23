package layout

import (
	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onedocument/internal/textcore"
	"recursiveai.org/go/onedocument/layout/mathbox"
)

// What package textset gives the rest of the module.
func init() {
	textcore.NewSetter = func(fonts any) any { return &setter{fonts.(*Fonts), newFontCache()} }
	textcore.Prefer = func(fonts any, faces []textcore.FontFace) any { return fonts.(*Fonts).preferring(faces...) }
	textcore.WithHints = func(fonts any, hints []textcore.FontHint) any { return fonts.(*Fonts).withHints(hints...) }
	textcore.SetMath = func(found, options, owner any) (any, error) {
		return setMath(found.(equation.Found), options.(mathbox.Options), owner)
	}
	textcore.MathSpan = func(math, style any, start int) any { return math.(*MathSource).span(style.(*Style), start) }
	textcore.SplitDisplayMath = func(spans any) any { return splitDisplayMath(spans.([]Span)) }
}
