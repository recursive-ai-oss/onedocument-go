package chart

import (
	"math"
	"strconv"
)

// Scale is the numbering of a value axis.
type Scale struct {
	Min, Max             float64
	MajorUnit, MinorUnit float64
	// LogBase is the base of a logarithmic axis, 0 for a linear one. The
	// units of a logarithmic axis are factors.
	LogBase float64
}

// maxTicks bounds the ticks of an axis whose file asks for absurd units.
const maxTicks = 1000

// Ticks returns the major tick values from Min to Max, at most 1001 of them.
func (s Scale) Ticks() []float64 {
	var out []float64
	if s.LogBase > 1 {
		for v := s.Min; v <= s.Max*(1+1e-9) && len(out) <= maxTicks; v = round(v * s.LogBase) {
			out = append(out, v)
			if v <= 0 {
				break
			}
		}
		return out
	}
	if !(s.MajorUnit > 0) {
		return []float64{s.Min, s.Max}
	}
	for i := range maxTicks + 1 {
		v := round(s.Min + float64(float64(i)*s.MajorUnit))
		if v > s.Max+float64(s.MajorUnit*1e-6) {
			break
		}
		if math.Abs(v) < s.MajorUnit*1e-9 {
			v = 0
		}
		out = append(out, v)
	}
	return out
}

// Position returns where v lies on the axis, 0 at Min and 1 at Max.
func (s Scale) Position(v float64) float64 {
	lo, hi := s.Min, s.Max
	if s.LogBase > 1 {
		if v <= 0 {
			return 0
		}
		lo, hi, v = math.Log(lo), math.Log(hi), math.Log(v)
	}
	if hi == lo {
		return 0
	}
	return (v - lo) / (hi - lo)
}

// round drops the noise that binary arithmetic leaves after the fifteenth
// digit.
func round(v float64) float64 {
	if math.IsInf(v, 0) || math.IsNaN(v) {
		return v
	}
	r, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 14, 64), 64)
	return r
}

// ScaleAxis returns the scale of a value axis for data that runs from dataMin
// to dataMax. a may be nil; its Min, Max, MajorUnit, MinorUnit and LogBase are
// taken as they are. percentStacked is set for the axis of a 100 % stacked
// group, whose data are fractions.
//
// The automatic bounds are those Excel gives, which Microsoft Knowledge Base
// article 101939 describes: for positive data the minimum is 0 and the maximum
// the first major unit above max * 1.05 when max - min is more than a sixth of
// max. Otherwise the maximum is the first major unit above
// max + (max - min) / 20 and the minimum the first one below
// min - (max - min) / 20. Negative data mirror this. The major unit is the
// smallest of 1, 2 or 5 times a power of ten that gives at most ten intervals.
func ScaleAxis(a *Axis, dataMin, dataMax float64, percentStacked bool) Scale {
	return scaleAxis(a, dataMin, dataMax, percentStacked, 10)
}

func scaleAxis(a *Axis, lo, hi float64, percent bool, intervals int) Scale {
	if a == nil {
		a = &Axis{}
	}
	finite := func(v float64) bool { return !math.IsNaN(v) && math.Abs(v) <= 1e307 }
	if !finite(lo) || !finite(hi) {
		lo, hi = 0, 1
	}
	if lo > hi {
		lo, hi = hi, lo
	}
	fixedMin, fixedMax := a.Min.Set && finite(a.Min.Value), a.Max.Set && finite(a.Max.Value)
	if a.LogBase.Set && a.LogBase.Value > 1 {
		return logScale(a, lo, hi)
	}
	var low, high float64
	switch {
	case percent:
		low, high = 0, 1
		if lo < 0 {
			low = -1
			if hi <= 0 {
				high = 0
			}
		}
	default:
		dlo, dhi := lo, hi
		if fixedMin {
			dlo = a.Min.Value
			dhi = max(dhi, dlo)
		}
		if fixedMax {
			dhi = a.Max.Value
			dlo = min(dlo, dhi)
		}
		span := dhi - dlo
		switch {
		case span == 0 && dlo == 0:
			low, high = 0, 1
		case span == 0 && dlo > 0:
			low, high = 0, float64(dhi*1.05)
		case span == 0:
			low, high = float64(dlo*1.05), 0
		case dlo >= 0 && span <= dhi/6:
			low, high = max(0, dlo-span/2), dhi+span/20
		case dlo >= 0 && fixedMin:
			low, high = 0, dhi+span/20
		case dlo >= 0:
			low, high = 0, float64(dhi*1.05)
		case dhi <= 0 && span <= -dlo/6:
			low, high = dlo-span/20, min(0, dhi+span/2)
		case dhi <= 0 && fixedMax:
			low, high = dlo-span/20, 0
		case dhi <= 0:
			low, high = float64(dlo*1.05), 0
		default:
			low, high = dlo-span/20, dhi+span/20
		}
	}
	if fixedMin {
		low = a.Min.Value
	}
	if fixedMax {
		high = a.Max.Value
	}
	// A range too narrow to divide is widened.
	if !(high-low > 1e-290) {
		high = low + max(1, math.Abs(low)/10)
		if fixedMax && !fixedMin {
			low, high = a.Max.Value-max(1, math.Abs(a.Max.Value)/10), a.Max.Value
		}
	}
	bounds := func(unit float64) (float64, float64) {
		bottom, top := low, high
		if !fixedMin {
			bottom = round(math.Floor(low/unit+1e-9) * unit)
		}
		if !fixedMax {
			top = round(bottom + float64(math.Ceil((high-bottom)/unit-1e-9)*unit))
		}
		return bottom, top
	}
	unit := a.MajorUnit.Value
	if !a.MajorUnit.Set || !(unit > 0) || (high-low)/unit > maxTicks {
		intervals = max(intervals, 2)
		power := math.Pow(10, math.Floor(math.Log10((high-low)/float64(intervals))))
		if !(power > 0) {
			power = 1
		}
	search:
		for ; ; power *= 10 {
			for _, m := range []float64{1, 2, 5} {
				unit = round(m * power)
				bottom, top := bounds(unit)
				if !((top-bottom)/unit > float64(intervals)+1e-9) {
					break search
				}
			}
		}
	}
	s := Scale{MajorUnit: unit, MinorUnit: round(unit / 5)}
	s.Min, s.Max = bounds(unit)
	if a.MinorUnit.Set && a.MinorUnit.Value > 0 {
		s.MinorUnit = a.MinorUnit.Value
	}
	return s
}

func logScale(a *Axis, lo, hi float64) Scale {
	base := a.LogBase.Value
	if hi <= 0 {
		lo, hi = 1, base
	} else if lo <= 0 {
		lo = min(1, hi)
	}
	power := func(v float64, to func(float64) float64, nudge float64) float64 {
		return round(math.Pow(base, to(math.Log(v)/math.Log(base)+nudge)))
	}
	s := Scale{Min: power(lo, math.Floor, 1e-9), Max: power(hi, math.Ceil, -1e-9), MajorUnit: base, MinorUnit: base, LogBase: base}
	if a.Min.Set && a.Min.Value > 0 {
		s.Min = a.Min.Value
	}
	if a.Max.Set && a.Max.Value > 0 {
		s.Max = a.Max.Value
	}
	if !(s.Max > s.Min) {
		s.Max = s.Min * base
	}
	return s
}

// LabelSkip returns n such that showing every n-th of count category labels
// keeps them apart, when each category has slotWidth of room and the widest
// label needs labelWidth.
func LabelSkip(count int, slotWidth, labelWidth float64) int {
	if count <= 1 || !(labelWidth > 0) {
		return 1
	}
	if !(slotWidth > 0) {
		return count
	}
	n := math.Ceil(labelWidth/slotWidth - 1e-9)
	return int(max(1, min(n, float64(count))))
}
