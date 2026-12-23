package mathbox

import (
	"math"
	"recursiveai.org/go/onedocument/layout/mathbox/mathtable"
	"slices"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onefont"
)

// Length is a distance or a position in units of 1/127000 of a point, chosen so
// that twips, EMUs, half points and eighths of a point are all whole. Package
// layout calls the same type Length.
type Length int64

// Point is one typographic point.
const Point Length = 127000

const twip = Point / 20

// Points returns the length in points.
func (l Length) Points() float64 { return float64(l) / float64(Point) }

// Fonts finds the faces an equation is drawn with.
type Fonts interface {
	// Face returns the face of a family and the family's name, or nil.
	Face(family string, bold, italic bool) (*onefont.Face, string)
	// Covering returns a face that has the character, or nil.
	Covering(r rune, bold, italic bool) (*onefont.Face, string)
}

// Format is how the text of a run looks.
type Format struct {
	// Size is the em size; zero is that of the equation.
	Size Length
	// Color is RRGGBB, "" for the default.
	Color string
	// Font is the family of normal (not mathematical) text, "" for the math
	// font.
	Font string
}

// Options say how an equation is set.
type Options struct {
	// Fonts is required.
	Fonts Fonts
	// Size is the em size of the text; zero is 10 points.
	Size Length
	// Color is that of rules and of runs without their own.
	Color string
	// Display sets the equation on a line of its own: large operators, limits
	// above and below, full-size fractions, and line breaking.
	Display bool
	// Width is the room of a display equation, which is broken to fit it; zero
	// sets no limit.
	Width Length
	// Settings are those of the document; the zero value is
	// [equation.DefaultSettings].
	Settings equation.Settings
	// Format gives the look of a run. Without it the run's own w:rPr is read.
	Format func(run equation.Item) Format
}

// Glyph is one glyph. X, Y is where its origin goes, from the left of the box
// and down from the first baseline.
type Glyph struct {
	Face   *onefont.Face
	Family string
	ID     onefont.GlyphID
	X, Y   Length
	// Size is the em size the glyph is drawn at, and Advance its width there.
	Size, Advance Length
	// Color is RRGGBB, "" for the default.
	Color string
	// Text is the character the glyph shows, "" for a piece of a larger one.
	Text string
}

// Rule is a filled rectangle; X, Y is its top left corner.
type Rule struct {
	X, Y, Width, Height Length
	Color               string
}

// Stroke is a straight line that is not along the axes.
type Stroke struct {
	X1, Y1, X2, Y2, Thickness Length
	Color                     string
}

// Box is a set equation. Positions are from its left edge and first baseline,
// y growing downwards.
type Box struct {
	Width, Ascent, Descent Length
	// Lines is the number of lines the equation is broken into.
	Lines   int
	Glyphs  []Glyph
	Rules   []Rule
	Strokes []Stroke
	// Notes are the codes of what was approximated or left out:
	// "math.no-math-table", "math.font-table" (a damaged table),
	// "math.unknown-element", "math.glyph-missing" and "math.limit".
	Notes []string
}

// Limits on what one equation draws.
const (
	maxAtoms  = 20_000
	maxGlyphs = 100_000
	maxSize   = 4096 * Point
)

type layouter struct {
	o      Options
	s      equation.Settings
	face   *onefont.Face
	family string
	table  *mathtable.Table
	consts [mathtable.NumConstants]int32
	upem   int64
	atoms  int
	// drawn counts the glyphs, rules and strokes copied from box to box.
	drawn  int
	notes  []string
	bounds map[boundsKey]onefont.Rect
}

type boundsKey struct {
	face *onefont.Face
	id   onefont.GlyphID
}

func (l *layouter) note(code string) {
	if !slices.Contains(l.notes, code) {
		l.notes = append(l.notes, code)
	}
}

// Layout sets an equation. It fails with [diag.ErrUnsupported] when the fonts
// have none to draw with.
func Layout(eq equation.Equation, o Options) (*Box, error) {
	if o.Size <= 0 {
		o.Size = 10 * Point
	}
	o.Size = min(o.Size, maxSize)
	o.Width = max(0, o.Width)
	if o.Settings == (equation.Settings{}) {
		o.Settings = equation.DefaultSettings()
	}
	l := &layouter{o: o, s: o.Settings, bounds: map[boundsKey]onefont.Rect{}}
	if o.Fonts != nil {
		l.face, l.family = o.Fonts.Face(l.s.MathFont, false, false)
		for _, r := range []rune{'∑', 'x'} {
			if l.face == nil {
				l.face, l.family = o.Fonts.Covering(r, false, false)
			}
		}
	}
	if l.face == nil {
		return nil, diag.NewError(diag.ErrUnsupported, "math.no-font", diag.Location{}, "there is no font to set the equation with")
	}
	l.upem = int64(max(16, l.face.UnitsPerEm()))
	table, err := mathtable.Read(l.face)
	switch {
	case err != nil:
		l.note("math.font-table")
	case table == nil:
		l.note("math.no-math-table")
	}
	if table != nil {
		l.table, l.consts = table, table.Constants
	} else {
		for i, v := range plainConstants {
			if c := mathtable.Constant(i); c != mathtable.ScriptPercentScaleDown && c != mathtable.ScriptScriptPercentScaleDown && c != mathtable.RadicalDegreeBottomRaisePercent {
				v = int32(mulDiv(int64(v), l.upem, 1000))
			}
			l.consts[i] = v
		}
	}

	b := l.equation(eq)
	return &Box{Width: b.w, Ascent: b.asc, Descent: b.desc, Lines: b.lines, Glyphs: b.glyphs, Rules: b.rules,
		Strokes: b.strokes, Notes: l.notes}, nil
}

// plainConstants stand in for the table a font does not have, in thousandths of
// the em, after the proportions of TeX (The TeXbook, appendix G).
var plainConstants = [mathtable.NumConstants]int32{70, 50, 1500, 1200, 150, 250, 450, 660, 200, 360, 50, 360, 290, 110, 390, 180,
	360, 50, 110, 300, 135, 600, 440, 680, 345, 690, 150, 300, 300, 600, 100, 110, 400, 680, 345, 690, 50, 120, 50, 50, 120,
	100, 50, 150, 50, 50, 150, 50, 50, 60, 150, 50, 50, 270, -550, 60}

// mulDiv returns a*b/c rounded to the nearest, half away from zero. c is
// positive.
func mulDiv(a, b, c int64) int64 {
	p := a * b
	if p < 0 {
		return -((-p + c/2) / c)
	}
	return (p + c/2) / c
}

// units rounds a coordinate of a glyph outline to whole font units.
func units(v float32) int64 {
	f := float64(v)
	if !(f > -1<<20 && f < 1<<20) {
		return 0
	}
	return int64(math.Round(f))
}
