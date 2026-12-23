package calc

import (
	"math"
	"strings"
)

func init() {
	register(
		Function{Name: "DATE", MinArgs: 3, MaxArgs: 3, Eval: date},
		Function{Name: "TODAY", MinArgs: 0, MaxArgs: 0, Volatile: true, Eval: today},
		Function{Name: "NOW", MinArgs: 0, MaxArgs: 0, Volatile: true, Eval: now},
		Function{Name: "DATEVALUE", MinArgs: 1, MaxArgs: 1, Eval: dateValue},
		Function{Name: "TIMEVALUE", MinArgs: 1, MaxArgs: 1, Eval: timeValue},
	)
	classic("TIME", 3, 3, timeOfDay)
	classic("YEAR", 1, 1, func(r *argReader) float64 { return float64(r.c.ymdOf(r.day(0)).y) })
	classic("MONTH", 1, 1, func(r *argReader) float64 { return float64(r.c.ymdOf(r.day(0)).m) })
	classic("DAY", 1, 1, func(r *argReader) float64 { return float64(r.c.ymdOf(r.day(0)).d) })
	classic("HOUR", 1, 1, clockPart(3600, 24))
	classic("MINUTE", 1, 1, clockPart(60, 60))
	classic("SECOND", 1, 1, clockPart(1, 60))
	classic("WEEKDAY", 1, 2, weekday)
	toolPak("WEEKNUM", 1, 2, weekNumber)
	classic("ISOWEEKNUM", 1, 1, isoWeek)
	toolPak("EDATE", 2, 2, monthsAway(false))
	toolPak("EOMONTH", 2, 2, monthsAway(true))
	classic("DAYS", 2, 2, func(r *argReader) float64 {
		// An error value wins over a date out of range.
		for _, v := range r.args {
			if v.kind == KindError {
				r.fail(v.code)
			}
		}
		end, start := r.day(0), r.day(1)
		return float64(end - start)
	})
	classic("DAYS360", 2, 3, days360)
	classic("DATEDIF", 3, 3, func(r *argReader) float64 { return dateDif(r) })
	toolPak("YEARFRAC", 2, 3, func(r *argReader) float64 {
		// The basis is looked at before the dates.
		basis := r.basis(2)
		start, end := r.day(0), r.day(1)
		if !r.ok() {
			return 0
		}
		return r.c.yearFraction(start, end, basis)
	})
}

// date is DATE(year, month, day). Years below 1900 count from 1900, and month
// and day roll over into the neighbouring years and months.
func date(c *Call, args []Value) Value {
	var n [3]float64
	for i := range n {
		f, code := c.Number(args[i])
		if code != 0 {
			return ErrorValue(code)
		}
		if math.Abs(f) > 1e7 {
			return ErrorValue(ErrorNum)
		}
		n[i] = math.Floor(f)
	}
	y := int(n[0])
	if y < 1900 {
		y += 1900
	}
	// The month, after rolling over, must be one the date system has.
	first := 1900
	if c.Date1904() {
		first = 1904
	}
	if year := y + floorDiv(int(n[1])-1, 12); y < 0 || y > 9999 || year < first || year > 9999 {
		return ErrorValue(ErrorNum)
	}
	serial, ok := dateSerial(y, int(n[1]), int(n[2]), c.Date1904())
	if !ok {
		return ErrorValue(ErrorNum)
	}
	return NumberValue(serial)
}

// serialNow is the evaluator's clock as a serial number.
func serialNow(c *Call) (float64, bool) {
	return dateSystem(c.Date1904()).FromTime(c.Now())
}

func today(c *Call, _ []Value) Value {
	f, ok := serialNow(c)
	if !ok {
		return ErrorValue(ErrorNum)
	}
	return NumberValue(math.Floor(f))
}

func now(c *Call, _ []Value) Value {
	f, ok := serialNow(c)
	if !ok {
		return ErrorValue(ErrorNum)
	}
	return NumberValue(f)
}

// dateText reads a text that is a date, a time or both, which a plain number
// is not.
func dateText(c *Call, v Value) (float64, ErrorCode) {
	switch {
	case v.kind == KindError:
		return 0, v.code
	case v.kind != KindText || len(v.str) > 255:
		return 0, ErrorValueError
	}
	s := strings.Trim(v.str, " ")
	if _, amount := parseAmount(s); amount || s == "" {
		return 0, ErrorValueError
	}
	f, ok := parseDateTime(s, c.NumberContext())
	if !ok {
		return 0, ErrorValueError
	}
	return f, 0
}

func dateValue(c *Call, args []Value) Value {
	f, code := dateText(c, args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	return NumberValue(math.Floor(f))
}

func timeValue(c *Call, args []Value) Value {
	f, code := dateText(c, args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	return NumberValue(f - math.Floor(f))
}

// timeOfDay is TIME: the fraction of a day that hours, minutes and seconds come
// to, whole days dropped.
func timeOfDay(r *argReader) float64 {
	h, m, s := r.whole(0), r.whole(1), r.whole(2)
	r.require(h <= 32767 && m <= 32767 && s <= 32767)
	days := (float64(h*3600) + float64(m*60) + s) / 86400
	r.require(days >= 0)
	return days - math.Floor(days)
}

// clockPart makes HOUR, MINUTE and SECOND, which round the time of day to a
// whole second first.
func clockPart(unit, modulus int) func(r *argReader) float64 {
	return func(r *argReader) float64 {
		f := r.num(0)
		r.serial(f)
		if !r.ok() {
			return 0
		}
		seconds := int(math.Round((f - math.Floor(f)) * 86400))
		return float64(seconds / unit % modulus)
	}
}

// dayOfWeek is Excel's day of the week, 0 for Sunday.
func (c *Call) dayOfWeek(serial int) int { return int(dateSystem(c.Date1904()).Weekday(serial)) }

func weekday(r *argReader) float64 {
	day := r.day(0)
	kind := math.Trunc(r.opt(1, 1))
	if !r.ok() {
		return 0
	}
	w := r.c.dayOfWeek(day)
	switch {
	case kind == 1:
		return float64(w + 1)
	case kind == 2:
		return float64((w+6)%7 + 1)
	case kind == 3:
		return float64((w + 6) % 7)
	case kind >= 11 && kind <= 17:
		// 11 starts the week on Monday, 17 on Sunday.
		return float64((w-(int(kind)-10)%7+7)%7 + 1)
	}
	r.fail(ErrorNum)
	return 0
}

// weekNumber is WEEKNUM: the week holding 1 January is week 1, except with
// return type 21, which numbers weeks as ISO 8601 does.
func weekNumber(r *argReader) float64 {
	day := r.day(0)
	kind := math.Trunc(r.opt(1, 1))
	if !r.ok() {
		return 0
	}
	first := 0 // the day a week starts on, 0 for Sunday
	switch {
	// Excel also takes 22, and counts from Sunday.
	case kind == 1 || kind == 17 || kind == 22:
	case kind == 2 || kind == 11:
		first = 1
	case kind >= 12 && kind <= 16:
		first = int(kind) - 10
	case kind == 21:
		return float64(r.c.isoWeek(day))
	default:
		r.fail(ErrorNum)
		return 0
	}
	newYear := r.c.serialOf(r.c.ymdOf(day).y, 1, 1)
	before := (r.c.dayOfWeek(newYear) - first + 7) % 7
	return float64(floorDiv(day-newYear+before, 7) + 1)
}

// isoWeek is the ISO 8601 week number: that of the year which holds the week's
// Thursday.
func (c *Call) isoWeek(day int) int {
	thursday := day - (c.dayOfWeek(day)+6)%7 + 3
	var newYear int
	switch first := c.serialOf(c.ymdOf(0).y, 1, 1); {
	case thursday < first:
		newYear = first - 365
	default:
		newYear = c.serialOf(c.ymdOf(thursday).y, 1, 1)
	}
	return (thursday-newYear)/7 + 1
}

func isoWeek(r *argReader) float64 {
	day := r.day(0)
	if !r.ok() {
		return 0
	}
	return float64(r.c.isoWeek(day))
}

// monthsAway makes EDATE and EOMONTH.
func monthsAway(toEnd bool) func(r *argReader) float64 {
	return func(r *argReader) float64 {
		day := r.day(0)
		months := r.whole(1)
		r.require(math.Abs(months) <= 200000)
		if !r.ok() {
			return 0
		}
		from := r.c.ymdOf(day)
		// A month before January 1900 is before the first date, although
		// 31 December 1899 would be day 0.
		r.require((from.y*12+from.m-1+int(months))/12 >= 1900)
		var result int
		if from.d == 0 && !toEnd {
			// Day 0 of January 1900 moves as the day before a month's first.
			result = r.c.serialOf(from.y+int(months)/12, from.m+int(months)%12, 1) - 1
		} else {
			result = r.c.addMonths(from, int(months), toEnd)
		}
		r.require(result >= 0 && result <= dateSystem(r.c.Date1904()).MaxDay())
		return float64(result)
	}
}

// days360 is DAYS360, by the US method unless the third argument asks for the
// European one. Its US rule differs from that of the securities functions.
func days360(r *argReader) float64 {
	start, end := r.num(0), r.num(1)
	european := false
	if len(r.args) > 2 && r.ok() {
		b, code := ToBool(r.args[2])
		if code != 0 {
			r.fail(code)
		}
		european = b
	}
	from, to := r.serial(start), r.serial(end)
	if !r.ok() {
		return 0
	}
	a, b := r.c.ymdOf(from), r.c.ymdOf(to)
	if european {
		return float64(days360European(a, b))
	}
	// The end of February, of 29 days in 1900, counts as the 30th.
	if a.d == 31 || a.m == 2 && a.d == daysInMonth(a.y, 2) {
		a.d = 30
	}
	if b.d == 31 {
		if a.d < 30 {
			b.d, b.m = 1, b.m+1
		} else {
			b.d = 30
		}
	}
	return float64(days30(a, b))
}

// dateDif is DATEDIF, the difference of two dates in whole years, months or
// days, or in what is left over after the larger unit.
func dateDif(r *argReader) float64 {
	start, end := r.num(0), r.num(1)
	if !r.ok() {
		return 0
	}
	unit, code := r.c.Text(r.args[2])
	if code != 0 {
		r.fail(code)
	}
	from, to := r.serial(start), r.serial(end)
	r.require(from <= to)
	if !r.ok() {
		return 0
	}
	a, b := r.c.ymdOf(from), r.c.ymdOf(to)
	months := (b.y-a.y)*12 + b.m - a.m
	if b.d < a.d {
		months--
	}
	switch strings.ToUpper(unit) {
	case "Y":
		return float64(months / 12)
	case "M":
		return float64(months)
	case "D":
		return float64(to - from)
	case "YM":
		return float64(months % 12)
	case "MD":
		if b.d >= a.d {
			return float64(b.d - a.d)
		}
		// Counted from the start's day in the month before the end, which
		// gives Excel's negative answers after a short month.
		m, y := b.m-1, b.y
		if m == 0 {
			m, y = 12, y-1
		}
		return float64(to - (r.c.serialOf(y, m, 1) + a.d - 1))
	case "YD":
		y := b.y
		if b.m < a.m || b.m == a.m && b.d < a.d {
			y--
		}
		// A start on 29 February counts as the 28th in a common year.
		return float64(to - r.c.serialOf(y, a.m, min(a.d, monthDays(y, a.m))))
	}
	r.fail(ErrorNum)
	return 0
}
