// Package textset is the parts of the text engine of package layout that only
// the packages of this module use.
package textset

import (
	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onedocument/internal/textcore"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/mathbox"
	"recursiveai.org/go/onefont"
)

// Setter shapes many paragraphs, remembering the fonts it has looked up. It is
// for one goroutine.
type Setter interface {
	// Shape is [layout.Fonts.Shape].
	Shape(p layout.Paragraph) (*layout.Shaped, error)
	// Aligned returns a shaped paragraph set with another alignment without
	// shaping it again, and false when it has to be shaped anew.
	Aligned(s *layout.Shaped, align layout.Align) (*layout.Shaped, bool)
	// Single sets a short text in one style as one line, without the steps a
	// paragraph takes: the line and substitutions that Shape of the text, with
	// the style as that of the paragraph mark too, gives at unlimited width.
	// It is false for a text that needs Shape.
	Single(text string, st *layout.Style) (*layout.Line, []layout.Substitution, bool)
	// Symbol returns the text and family to draw a bullet of a symbol font
	// with: unchanged when the set has the family, else the Unicode
	// characters that look like the common bullets of Symbol and Wingdings,
	// with the family left to the caller.
	Symbol(text, family string) (string, string)
}

// NewSetter returns a setter of paragraphs with the fonts of the set.
func NewSetter(f *layout.Fonts) Setter { return textcore.NewSetter(f).(Setter) }

// Prefer returns a set in which each of the faces serves its own family before
// the fonts of f; f is not changed. They stand in for other families only where
// f has nothing to draw with. A face that is not a font is left out.
func Prefer(f *layout.Fonts, faces ...textcore.FontFace) *layout.Fonts {
	return textcore.Prefer(f, faces).(*layout.Fonts)
}

// WithHints returns a set that chooses the stand-ins for missing families by
// what is said about them; f is not changed. Without a usable hint the choice
// is that of f.
func WithHints(f *layout.Fonts, hints ...textcore.FontHint) *layout.Fonts {
	return textcore.WithHints(f, hints).(*layout.Fonts)
}

// SetMath sets an equation for a line. o gives the fonts, the size and the
// rest that the equation is set with, and is kept to break the equation when it
// is wider than the line's room. owner comes back as [layout.MathSource.Owner].
// The error is that of [mathbox.Layout].
func SetMath(found equation.Found, o mathbox.Options, owner any) (*layout.MathSource, error) {
	m, err := textcore.SetMath(found, o, owner)
	if err != nil {
		return nil, err
	}
	return m.(*layout.MathSource), nil
}

// MathSpan returns the object span that stands for the equation in a
// paragraph, with the given style and [layout.Span.Start].
func MathSpan(m *layout.MathSource, style *layout.Style, start int) layout.Span {
	return textcore.MathSpan(m, style, start).(layout.Span)
}

// SplitDisplayMath returns the spans of a paragraph with every display
// equation on a line of its own. It returns spans itself when there is none.
func SplitDisplayMath(spans []layout.Span) []layout.Span {
	return textcore.SplitDisplayMath(spans).([]layout.Span)
}

// FontMetrics returns the metrics of the face that f draws the family with, and
// zeros when f has no font.
func FontMetrics(f *layout.Fonts, family string, bold, italic bool) onefont.Metrics {
	return textcore.FontMetrics(f, family, bold, italic).(onefont.Metrics)
}
