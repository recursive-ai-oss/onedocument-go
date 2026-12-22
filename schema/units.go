package schema

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// The units of measured values. In a document each is written as a whole number
// of its unit, or, where the schema also allows a universal measure, as a
// number followed by mm, cm, in, pt, pc or pi (ECMA-376 Part 1, 22.9.2.15).
// Reading converts either form to the unit, rounding to the nearest whole one;
// writing always writes the number.
type (
	// Twips counts twentieths of a point.
	Twips int64
	// HalfPoints counts halves of a point.
	HalfPoints int64
	// CentiPoints counts hundredths of a point.
	CentiPoints int64
	// EMU counts English Metric Units, 12,700 to a point.
	EMU int64
	// Angle counts sixtieths of a thousandth of a degree.
	Angle int64
	// Percent counts thousandths of a percent: 100% is 100,000. Strict
	// documents write it with a percent sign, Transitional ones as the number.
	Percent int64
)

// Points returns the value in points.
func (v Twips) Points() float64 { return float64(v) / 20 }

// Points returns the value in points.
func (v HalfPoints) Points() float64 { return float64(v) / 2 }

// Points returns the value in points.
func (v CentiPoints) Points() float64 { return float64(v) / 100 }

// Points returns the value in points.
func (v EMU) Points() float64 { return float64(v) / 12700 }

// Degrees returns the angle in degrees.
func (v Angle) Degrees() float64 { return float64(v) / 60000 }

// Ratio returns the percentage as a fraction: 1 is 100%.
func (v Percent) Ratio() float64 { return float64(v) / 100000 }

// Unit is one of the measured types that admit a universal measure or are
// plain counts.
type Unit interface {
	Twips | HalfPoints | CentiPoints | EMU | Angle
}

func perPoint[T Unit]() float64 {
	var zero T
	switch any(zero).(type) {
	case Twips:
		return 20
	case HalfPoints:
		return 2
	case CentiPoints:
		return 100
	case EMU:
		return 12700
	}
	return 0 // an angle has no length
}

// ParseUniversalMeasure reads a universal measure such as "1.5in" or "12pt"
// and returns it in points.
func ParseUniversalMeasure(s string) (points float64, ok bool) {
	s = trim(s)
	if len(s) < 3 {
		return 0, false
	}
	var factor float64
	switch s[len(s)-2:] {
	case "pt":
		factor = 1
	case "pc", "pi":
		factor = 12
	case "in":
		factor = 72
	case "cm":
		factor = 72 / 2.54
	case "mm":
		factor = 72 / 25.4
	default:
		return 0, false
	}
	v, ok := ParseFloat(s[:len(s)-2])
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v * factor, true
}

// whole rounds to an int64, failing outside its range.
func whole(v float64) (int64, bool) {
	v = math.Round(v)
	if math.IsNaN(v) || v < math.MinInt64 || v >= math.MaxInt64 {
		return 0, false
	}
	return int64(v), true
}

// ParseMeasure reads a measured value in the unit T.
func ParseMeasure[T Unit](s string) (T, bool) {
	if v, ok := ParseInt(s); ok {
		return T(v), true
	}
	if per := perPoint[T](); per != 0 {
		if pt, ok := ParseUniversalMeasure(s); ok {
			v, ok := whole(pt * per)
			return T(v), ok
		}
	}
	return 0, false
}

// Measure returns a measured attribute of n in the unit T.
func Measure[T Unit](n markup.Node, space, local string) (T, bool) {
	s, ok := n.Attr(space, local)
	if !ok {
		return 0, false
	}
	return ParseMeasure[T](s)
}

// SetMeasure sets a measured attribute of n.
func SetMeasure[T Unit](n markup.Node, space, local string, v T) error {
	return SetInt(n, space, local, int64(v))
}

// ParsePercent reads a percentage in either form: "50000" or "50%".
func ParsePercent(s string) (Percent, bool) {
	if number, ok := strings.CutSuffix(trim(s), "%"); ok {
		f, ok := ParseFloat(number)
		if !ok {
			return 0, false
		}
		v, ok := whole(f * 1000)
		return Percent(v), ok
	}
	v, ok := ParseInt(s)
	return Percent(v), ok
}

// FormatPercent writes a percentage for n: with a percent sign in a Strict
// document, as a number otherwise.
func FormatPercent(n markup.Node, v Percent) string {
	if strict(n) {
		return strconv.FormatFloat(float64(v)/1000, 'f', -1, 64) + "%"
	}
	return strconv.FormatInt(int64(v), 10)
}

// PercentAttr returns a percentage attribute of n.
func PercentAttr(n markup.Node, space, local string) (Percent, bool) {
	s, ok := n.Attr(space, local)
	if !ok {
		return 0, false
	}
	return ParsePercent(s)
}

// SetPercent sets a percentage attribute of n.
func SetPercent(n markup.Node, space, local string, v Percent) error {
	return SetAttr(n, space, local, FormatPercent(n, v))
}

// NumberOrPercent is a value that is written either as a plain number, whose
// unit depends on the element, or as a percentage.
type NumberOrPercent struct {
	Value   float64
	Percent bool // Value was followed by a percent sign
}

// String returns the value as a document writes it.
func (v NumberOrPercent) String() string {
	s := strconv.FormatFloat(v.Value, 'f', -1, 64)
	if v.Percent {
		s += "%"
	}
	return s
}

// ParseNumberOrPercent reads "150" or "150%".
func ParseNumberOrPercent(s string) (NumberOrPercent, bool) {
	number, percent := strings.CutSuffix(trim(s), "%")
	v, ok := ParseFloat(number)
	return NumberOrPercent{v, percent && ok}, ok
}

// NumberOrPercentAttr returns such an attribute of n.
func NumberOrPercentAttr(n markup.Node, space, local string) (NumberOrPercent, bool) {
	s, ok := n.Attr(space, local)
	if !ok {
		return NumberOrPercent{}, false
	}
	return ParseNumberOrPercent(s)
}

// SetNumberOrPercent sets such an attribute of n.
func SetNumberOrPercent(n markup.Node, space, local string, v NumberOrPercent) error {
	return SetAttr(n, space, local, v.String())
}
