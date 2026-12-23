package drawing

import (
	"math"
	"strconv"
	"strings"
)

// EMU is a length in English Metric Units, 914,400 to the inch and 12,700 to
// the point.
type EMU int64

// The EMU in common units.
const (
	EMUPerInch       EMU = 914400
	EMUPerPoint      EMU = 12700
	EMUPerCentimetre EMU = 360000
)

// Points returns the length in points.
func (e EMU) Points() float64 { return float64(e) / float64(EMUPerPoint) }

// EMUFromPoints returns the length nearest to p points.
func EMUFromPoints(p float64) EMU { return EMU(math.Round(float64(p * float64(EMUPerPoint)))) }

// Angle is an angle in 60,000ths of a degree, clockwise.
type Angle int32

// Degree is one degree as an [Angle].
const Degree Angle = 60000

// Degrees returns the angle in degrees.
func (a Angle) Degrees() float64 { return float64(a) / float64(Degree) }

// Percentage is a proportion in 1,000ths of a percent: 100000 is all of it.
type Percentage int32

// Percent100 is 100 %.
const Percent100 Percentage = 100000

// Fraction returns the percentage as a fraction, 1 for 100 %.
func (p Percentage) Fraction() float64 { return float64(p) / float64(Percent100) }

// TextPoints is a size or distance of text in hundredths of a point.
type TextPoints int32

// Points returns the size in points.
func (t TextPoints) Points() float64 { return float64(t) / 100 }

// Opt is a property that is either set or left to be inherited. The zero Opt is
// unset. It is the type of every optional property in this module.
type Opt[T any] struct {
	// Value is the value of a set property; it means nothing when Set is false.
	Value T
	// Set reports whether there is a value.
	Set bool
}

// Set returns a set property holding v.
func Set[T any](v T) Opt[T] { return Opt[T]{v, true} }

// Get returns the value and whether it is set.
func (o Opt[T]) Get() (T, bool) { return o.Value, o.Set }

// IsSet reports whether a value is set.
func (o Opt[T]) IsSet() bool { return o.Set }

// Or returns the value, or def when the property is unset.
func (o Opt[T]) Or(def T) T {
	if o.Set {
		return o.Value
	}
	return def
}

// inherit takes the value of base when o is unset.
func inherit[T any](o *Opt[T], base Opt[T]) {
	if !o.Set {
		*o = base
	}
}

// parseInt reads an integer, saturating at the range of 32 bits.
func parseInt(s string) (int64, bool) {
	v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return v, err == nil
}

// parsePercent reads ST_Percentage: an integer in 1,000ths of a percent, or in
// Strict documents a decimal followed by "%".
func parsePercent(s string) (Percentage, bool) {
	s = strings.TrimSpace(s)
	if num, ok := strings.CutSuffix(s, "%"); ok {
		f, err := strconv.ParseFloat(num, 64)
		if err != nil || math.IsNaN(f) {
			return 0, false
		}
		return Percentage(clampRound(float64(f*1000), math.MinInt32, math.MaxInt32)), true
	}
	v, ok := parseInt(s)
	if !ok {
		return 0, false
	}
	return Percentage(max(math.MinInt32, min(math.MaxInt32, v))), true
}

func clampRound(f, lo, hi float64) int64 {
	return int64(math.Round(min(max(f, lo), hi)))
}

// maxCoordinate is the largest magnitude of ST_Coordinate.
const maxCoordinate = 27273042316900

var measures = []struct {
	suffix string
	emu    float64
}{{"mm", 36000}, {"cm", 360000}, {"in", 914400}, {"pt", 12700}, {"pc", 152400}, {"pi", 152400}}

// parseEMU reads ST_Coordinate: EMU, or a number with a unit.
func parseEMU(s string) (EMU, bool) {
	s = strings.TrimSpace(s)
	if v, ok := parseInt(s); ok {
		return EMU(max(-maxCoordinate, min(maxCoordinate, v))), true
	}
	for _, m := range measures {
		if num, ok := strings.CutSuffix(s, m.suffix); ok {
			f, err := strconv.ParseFloat(num, 64)
			if err != nil || math.IsNaN(f) {
				return 0, false
			}
			return EMU(clampRound(float64(f*m.emu), -maxCoordinate, maxCoordinate)), true
		}
	}
	return 0, false
}

func parseBool(s string) (bool, bool) {
	switch strings.TrimSpace(s) {
	case "1", "true", "on":
		return true, true
	case "0", "false", "off":
		return false, true
	}
	return false, false
}
