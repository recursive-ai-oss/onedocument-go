package chart

import (
	"math"
	"slices"
	"time"

	"recursiveai.org/go/onedocument/numfmt"
)

// The time units of a date axis (ECMA-376 Part 1, 21.2.3.49).
const (
	unitDays = iota
	unitMonths
	unitYears
)

var timeUnits = map[string]int{"days": unitDays, "months": unitMonths, "years": unitYears}

// maxDateSlots bounds the places of a date axis, and maxDateCells the places
// times the series that are plotted on them.
const (
	maxDateSlots = 20000
	maxDateCells = 1000000
)

// dateScale is a date axis: a row of places one base unit apart, from the
// first date to the last.
type dateScale struct {
	system numfmt.DateSystem
	base   int
	start  int // the serial day of the first place
	n      int // the number of places
	// source maps a place to the point of the series that stands there, -1 for
	// none.
	source []int
	// major and minor are the places of the tick marks; minor is nil when the
	// axis gives no minor unit.
	major, minor []int
}

// ordinal numbers the months or years, so that they can be subtracted.
func (d *dateScale) ordinal(day, unit int) int {
	if unit == unitDays {
		return day
	}
	y, m, _, _ := d.system.Date(day)
	if unit == unitYears {
		return y
	}
	return y*12 + int(m) - 1
}

// after returns the serial day that lies n units after day, at the same day of
// the month or at the month's end.
func (d *dateScale) after(day, n, unit int) (int, bool) {
	if unit == unitDays {
		return day + n, day+n <= d.system.MaxDay()
	}
	y, m, dom, ok := d.system.Date(day)
	if !ok {
		return 0, false
	}
	if unit == unitYears {
		y += n
	} else {
		k := y*12 + int(m) - 1 + n
		y, m = k/12, time.Month(k%12+1)
	}
	for ; dom > 0; dom-- {
		if v, ok := d.system.Serial(y, m, dom); ok {
			return v, true
		}
	}
	return 0, false
}

// autoBase is the base unit Excel chooses: that of the smallest difference
// between two dates. days is sorted and has no duplicates.
func (d *dateScale) autoBase(days []int) int {
	base := unitYears
	if len(days) < 2 {
		return unitDays
	}
	for i := 1; i < len(days); i++ {
		for base > unitDays {
			if next, ok := d.after(days[i-1], 1, base); ok && next <= days[i] {
				break
			}
			base--
		}
	}
	return base
}

// places returns the places of the ticks every step units from the start.
func (d *dateScale) places(step float64, unit int) []int {
	unit = max(unit, d.base)
	n := int(max(1, min(step, 1e7)))
	last := d.ordinal(d.start, d.base) + d.n - 1
	var out []int
	for k := 0; k <= maxTicks && len(out) <= maxTicks; k++ {
		day, ok := d.after(d.start, k*n, unit)
		if !ok {
			break
		}
		p := d.ordinal(day, d.base) - d.ordinal(d.start, d.base)
		if d.ordinal(day, d.base) > last {
			break
		}
		out = append(out, p)
	}
	return out
}

// newDateScale lays the points of a chart out by date. It returns nil when the
// categories are not dates or the axis cannot hold them.
func (l *layouter) newDateScale(a *Axis, series []*Series) *dateScale {
	var data *Data
	points := 0
	for _, s := range series {
		points = max(points, s.Values.Len())
		if data == nil && s.Categories.Len() > 0 {
			data = s.Categories
		}
	}
	if data == nil || !data.Numeric {
		return nil
	}
	d := &dateScale{system: numfmt.Date1900}
	if l.c.Date1904 {
		d.system = numfmt.Date1904
	}
	day := func(v float64) (int, bool) {
		v = math.Floor(v)
		if !(v >= 0 && v <= float64(d.system.MaxDay())) {
			return 0, false
		}
		return int(v), true
	}
	var days []int
	for i, v := range data.Numbers {
		if i >= maxPoints {
			break
		}
		if k, ok := day(v); ok {
			days = append(days, k)
		} else {
			l.note("Points without a date are left out of the date axis.")
		}
	}
	if len(days) == 0 {
		return nil
	}
	slices.Sort(days)
	days = slices.Compact(days)
	first, last := days[0], days[len(days)-1]
	if a.Min.Set {
		if k, ok := day(a.Min.Value); ok {
			first = k
		}
	}
	if a.Max.Set {
		if k, ok := day(a.Max.Value); ok {
			last = k
		}
	}
	if last < first {
		last = first
	}
	if u, ok := timeUnits[a.BaseTimeUnit]; ok {
		d.base = u
	} else {
		d.base = d.autoBase(days)
	}
	limit := max(400, min(maxDateSlots, maxDateCells/max(len(series), 1)))
	d.start = first
	for {
		d.n = d.ordinal(last, d.base) - d.ordinal(first, d.base) + 1
		if d.n <= limit {
			break
		}
		if d.base == unitYears {
			l.note("The date axis spans too long a time; the dates are shown as categories.")
			return nil
		}
		d.base++
		l.note("The base unit of the date axis is too small for its span and was made larger.")
	}
	d.source = make([]int, d.n)
	for i := range d.source {
		d.source[i] = -1
	}
	origin := d.ordinal(first, d.base)
	for i := range min(points, len(data.Numbers)) {
		k, ok := day(data.Numbers[i])
		if !ok || k < first || k > last {
			continue
		}
		p := d.ordinal(k, d.base) - origin
		if p < 0 || p >= d.n {
			continue
		}
		if d.source[p] >= 0 {
			l.note("Several points of one date share its place on the axis; the last is drawn.")
		}
		d.source[p] = i
	}
	unit := func(name string) int {
		if u, ok := timeUnits[name]; ok {
			return u
		}
		return d.base
	}
	major, majorUnit := 1.0, d.base
	if a.MajorUnit.Set && a.MajorUnit.Value >= 1 {
		major, majorUnit = a.MajorUnit.Value, unit(a.MajorTimeUnit)
	}
	d.major = d.places(major, majorUnit)
	if a.MinorUnit.Set && a.MinorUnit.Value >= 1 {
		d.minor = d.places(a.MinorUnit.Value, unit(a.MinorTimeUnit))
	}
	return d
}

// dateLabels writes the date of every place in the number format of the axis, or
// of the data.
func (l *layouter) dateLabels(d *dateScale, a *Axis, series []*Series) []string {
	code := ""
	for _, s := range series {
		if s.Categories.Len() > 0 {
			code = s.Categories.FormatCode
			break
		}
	}
	if a.FormatCode != "" && (!a.SourceLinked || code == "") {
		code = a.FormatCode
	}
	if code == "" || code == "General" {
		code = "m/d/yyyy"
	}
	f, _ := numfmt.Parse(code)
	if f == nil {
		f = generalFormat
	}
	out := make([]string, d.n)
	for i := range out {
		if day, ok := d.after(d.start, i, d.base); ok {
			out[i], _ = f.FormatNumber(float64(day), numfmt.Options{DateSystem: d.system})
		}
	}
	return out
}
