// Package textcore is how package layout gives the rest of the module the parts
// of its text engine that are not public. Layout sets the variables when it is
// loaded; package textset calls them with their types restored, so use that.
package textcore

// FontFace is a font under names given to it.
type FontFace struct {
	Data []byte
	// Family is the name the face answers to, whatever the font states.
	Family       string
	Bold, Italic bool
}

// FontHint is what a document says about a font it names, which helps to choose
// a stand-in when the set lacks the family (ECMA-376 Part 1, 17.8.3).
type FontHint struct {
	Family string
	// Class is the w:family value of 17.8.3.10: "roman" has serifs, "swiss"
	// has none and "modern" has one width for all characters. Other values
	// say nothing.
	Class string
	// Panose is the PANOSE number of 17.8.3.13, twenty hexadecimal digits,
	// or empty. It decides before Class where it says anything.
	Panose string
}

// The functions of package layout. Each argument and result has the type that
// package textset gives it.
var (
	NewSetter        func(fonts any) any
	Prefer           func(fonts any, faces []FontFace) any
	WithHints        func(fonts any, hints []FontHint) any
	SetMath          func(found, options, owner any) (any, error)
	MathSpan         func(math, style any, start int) any
	SplitDisplayMath func(spans any) any
	FontMetrics      func(fonts any, family string, bold, italic bool) any
)
