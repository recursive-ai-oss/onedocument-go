package document

import (
	"math"
	"strconv"
	"strings"
)

// Twips is a length in twentieths of a point, 1440 to the inch.
type Twips int32

// Points returns the length in points.
func (t Twips) Points() float64 { return float64(t) / 20 }

// EMU returns the length in English Metric Units.
func (t Twips) EMU() EMU { return EMU(t) * 635 }

// TwipsFromPoints returns the length nearest to p points.
func TwipsFromPoints(p float64) Twips { return Twips(clampRound(float64(p * 20))) }

// HalfPoints is a length in halves of a point, the unit of font sizes.
type HalfPoints int32

// Points returns the length in points.
func (h HalfPoints) Points() float64 { return float64(h) / 2 }

// HalfPointsFromPoints returns the length nearest to p points.
func HalfPointsFromPoints(p float64) HalfPoints { return HalfPoints(clampRound(float64(p * 2))) }

// EighthPoints is a length in eighths of a point, the unit of border widths.
type EighthPoints int32

// Points returns the length in points.
func (e EighthPoints) Points() float64 { return float64(e) / 8 }

// EMU is a length in English Metric Units, 914400 to the inch.
type EMU int64

// Points returns the length in points.
func (e EMU) Points() float64 { return float64(e) / 12700 }

// EMUFromPoints returns the length nearest to p points.
func EMUFromPoints(p float64) EMU { return EMU(math.Round(float64(p * 12700))) }

func clampRound(f float64) int32 {
	switch {
	case f != f:
		return 0
	case f >= math.MaxInt32:
		return math.MaxInt32
	case f <= math.MinInt32:
		return math.MinInt32
	}
	return int32(math.Round(f))
}

// measure reads a signed measurement: a number in the attribute's own unit, or,
// as Strict documents may write it, a number followed by a unit (ECMA-376 Part
// 1, 22.9.2.15), which is converted using perPoint units to the point.
func measure(s string, perPoint float64) (int32, bool) {
	s = strings.TrimSpace(s)
	if n, err := strconv.ParseInt(s, 10, 32); err == nil {
		return int32(n), true
	}
	factor := 1.0
	if len(s) > 2 {
		var points float64
		switch s[len(s)-2:] {
		case "pt":
			points = 1
		case "in":
			points = 72
		case "cm":
			points = 72 / 2.54
		case "mm":
			points = 72 / 25.4
		case "pc", "pi":
			points = 12
		}
		if points != 0 {
			s, factor = s[:len(s)-2], float64(points*perPoint)
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f != f || math.IsInf(f, 0) {
		return 0, false
	}
	return clampRound(float64(f * factor)), true
}

// onOff reads ST_OnOff (ECMA-376 Part 1, 22.9.2.7).
func onOff(s string) bool {
	switch s {
	case "0", "false", "off", "none":
		return false
	}
	return true
}

// Opt is a property that is either set or left to be inherited. The zero Opt is
// unset.
type Opt[T any] struct {
	v   T
	set bool
}

// Set returns an Opt holding v.
func Set[T any](v T) Opt[T] { return Opt[T]{v, true} }

// Get returns the value and whether it is set.
func (o Opt[T]) Get() (T, bool) { return o.v, o.set }

// IsSet reports whether a value is set.
func (o Opt[T]) IsSet() bool { return o.set }

// Or returns the value, or def when unset.
func (o Opt[T]) Or(def T) T {
	if o.set {
		return o.v
	}
	return def
}

func over[T any](dst *Opt[T], src Opt[T]) {
	if src.set {
		*dst = src
	}
}

// Color is a colour as six hexadecimal digits, "RRGGBB", or "auto" for the
// colour the application chooses. The empty Color means none is given.
type Color string

// Auto is the automatic colour.
const Auto Color = "auto"

// RGB returns the components of the colour; ok is false for Auto, the empty
// colour and malformed values.
func (c Color) RGB() (r, g, b uint8, ok bool) {
	if len(c) != 6 {
		return 0, 0, 0, false
	}
	n, err := strconv.ParseUint(string(c), 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return uint8(n >> 16), uint8(n >> 8), uint8(n), true
}

// ColorRef is a colour as a document states it: a literal value, a theme colour,
// or both, in which case the theme colour wins and Value is what it came to
// when the file was saved.
type ColorRef struct {
	Value Color
	// Theme names a theme colour such as "accent1" or "text1".
	Theme string
	// Tint and Shade lighten and darken the theme colour; each is two
	// hexadecimal digits, "" for none.
	Tint, Shade string
}

// RGBColor returns a ColorRef for a literal "RRGGBB" value or "auto".
func RGBColor(v Color) ColorRef { return ColorRef{Value: v} }

// Border is one edge of a paragraph, run, table or cell border.
type Border struct {
	// Style is the line style, such as "single" or "double"; "nil" and
	// "none" draw nothing.
	Style string
	Width EighthPoints
	// Space is the distance to the content in points.
	Space  int
	Color  ColorRef
	Shadow bool
	Frame  bool
}

// Visible reports whether the border draws a line.
func (b Border) Visible() bool { return b.Style != "" && b.Style != "nil" && b.Style != "none" }

// Shading is the background of text, a paragraph or a cell.
type Shading struct {
	// Pattern is the pattern name, such as "clear" or "pct25".
	Pattern string
	// Fill is the background colour and Color that of the pattern.
	Fill, Color ColorRef
}

// Underline is the underlining of a run.
type Underline struct {
	// Style is the line style, such as "single", "double" or "none".
	Style string
	Color ColorRef
}

// TabStop is one tab stop of a paragraph.
type TabStop struct {
	Position Twips
	// Alignment is "start", "center", "end", "decimal", "bar", "num" or
	// "clear", which removes an inherited stop at the position.
	Alignment string
	// Leader is "", "dot", "hyphen", "underscore", "heavy" or "middleDot".
	Leader string
}

// Alignment is the justification of a paragraph. Start and End follow the
// direction of the paragraph, so in a right-to-left paragraph Start is the
// right edge.
type Alignment uint8

// The alignments.
const (
	AlignStart Alignment = iota
	AlignCenter
	AlignEnd
	AlignJustify
	AlignDistribute
	AlignLowKashida
	AlignMediumKashida
	AlignHighKashida
	AlignThaiDistribute
	AlignNumTab
)

var alignmentNames = [...]string{"left", "center", "right", "both", "distribute", "lowKashida", "mediumKashida", "highKashida", "thaiDistribute", "numTab"}

// String returns the name Transitional documents use.
func (a Alignment) String() string {
	if int(a) < len(alignmentNames) {
		return alignmentNames[a]
	}
	return "left"
}

func parseAlignment(s string) (Alignment, bool) {
	switch s {
	case "start":
		return AlignStart, true
	case "end":
		return AlignEnd, true
	}
	for i, n := range alignmentNames {
		if n == s {
			return Alignment(i), true
		}
	}
	return AlignStart, false
}

// LineRule says how LineSpacing.Value is read.
type LineRule uint8

// The line rules.
const (
	// LineMultiple gives Value in 240ths of a line.
	LineMultiple LineRule = iota
	// LineAtLeast gives Value as a minimum height in twips.
	LineAtLeast
	// LineExactly gives Value as the height in twips.
	LineExactly
)

var lineRuleNames = [...]string{"auto", "atLeast", "exact"}

// LineSpacing is the distance between the lines of a paragraph.
type LineSpacing struct {
	Value int32
	Rule  LineRule
}

// VertAlign places text on, above or below the baseline.
type VertAlign uint8

// The vertical alignments.
const (
	Baseline VertAlign = iota
	Superscript
	Subscript
)

var vertAlignNames = [...]string{"baseline", "superscript", "subscript"}
