package calc

import (
	"time"

	"recursiveai.org/go/onedocument/numfmt"
)

// Day counting, as the date and securities functions need it.

type ymd struct{ y, m, d int }

func (c *Call) ymdOf(serial int) ymd {
	y, m, d, _ := dateSystem(c.Date1904()).Date(serial)
	return ymd{y, int(m), d}
}

// monthDays is the length of a month of the real calendar, in which February
// 1900 has 28 days.
func monthDays(y, m int) int {
	return time.Date(y, time.Month(m)+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func leapYear(y int) bool { return monthDays(y, 2) == 29 }

// serialOf is the serial number of a date, which may lie before the first of
// the date system and then counts below its first day.
func (c *Call) serialOf(y, m, d int) int {
	system := dateSystem(c.Date1904())
	if n, ok := system.Serial(y, time.Month(m), d); ok {
		return n
	}
	day := civilDay(y, m, d)
	switch {
	case system == numfmt.Date1904:
		return day - civilDay(1904, 1, 1)
	case day < civilDay(1900, 3, 1):
		// Before Excel's 29 February 1900 the count is one short.
		return day - civilDay(1899, 12, 31)
	}
	return day - civilDay(1899, 12, 30)
}

// civilDay counts days of the real calendar.
func civilDay(y, m, d int) int {
	return int(time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

// addMonths moves a date by whole months. The day is kept, or cut to the
// length of the month reached; with toEnd it is the last day of that month.
func (c *Call) addMonths(at ymd, months int, toEnd bool) int {
	m := at.m - 1 + months
	y := at.y + floorDiv(m, 12)
	m -= floorDiv(m, 12)*12 - 1
	d := min(at.d, monthDays(y, m))
	if toEnd {
		d = monthDays(y, m)
	}
	return c.serialOf(y, m, d)
}

func lastOfFebruary(a ymd) bool { return a.m == 2 && a.d == monthDays(a.y, 2) }

func days30(a, b ymd) int { return (b.y-a.y)*360 + (b.m-a.m)*30 + b.d - a.d }

// days360US counts from a to b with months of 30 days by the US convention of
// the securities industry.
func days360US(a, b ymd) int {
	if lastOfFebruary(a) {
		if lastOfFebruary(b) {
			b.d = 30
		}
		a.d = 30
	}
	if b.d == 31 && a.d >= 30 {
		b.d = 30
	}
	a.d = min(a.d, 30)
	return days30(a, b)
}

func days360European(a, b ymd) int {
	a.d, b.d = min(a.d, 30), min(b.d, 30)
	return days30(a, b)
}

// dayCount counts the days from a to b on a day-count basis: 0 is US 30/360,
// 1 to 3 count actual days and 4 is European 30/360.
func (c *Call) dayCount(a, b, basis int) float64 {
	switch basis {
	case 0:
		return float64(days360US(c.ymdOf(a), c.ymdOf(b)))
	case 4:
		return float64(days360European(c.ymdOf(a), c.ymdOf(b)))
	}
	return float64(b - a)
}

// yearFraction is YEARFRAC: the years between two dates on a basis.
func (c *Call) yearFraction(a, b, basis int) float64 {
	if a > b {
		a, b = b, a
	}
	switch basis {
	case 0, 4:
		return c.dayCount(a, b, basis) / 360
	case 2:
		return float64(b-a) / 360
	case 3:
		return float64(b-a) / 365
	}
	from, to := c.ymdOf(a), c.ymdOf(b)
	year := 365.0
	switch {
	case from.y == to.y:
		if leapYear(from.y) {
			year = 366
		}
	case to.y == from.y+1 && (from.m > to.m || from.m == to.m && from.d >= to.d):
		// Less than a year apart: 366 when a 29 February lies between.
		if leapYear(from.y) && from.m <= 2 || leapYear(to.y) && (to.m > 2 || to.m == 2 && to.d == 29) {
			year = 366
		}
	default:
		year = float64(civilDay(to.y+1, 1, 1)-civilDay(from.y, 1, 1)) / float64(to.y-from.y+1)
	}
	return float64(b-a) / year
}
