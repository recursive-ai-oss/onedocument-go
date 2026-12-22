package calc

import (
	"time"

	"recursiveai.org/go/onedocument/numfmt"
)

// Serial day numbers are those of package numfmt, so that a formula and a
// number format never disagree about a date.

func dateSystem(date1904 bool) numfmt.DateSystem {
	if date1904 {
		return numfmt.Date1904
	}
	return numfmt.Date1900
}

// dateSerial returns the serial day of a date. Month and day may be out of
// range and roll over. In the 1900 system day 60 is the non-existent
// 29 February 1900, which Excel keeps.
func dateSerial(year, month, day int, date1904 bool) (float64, bool) {
	m := month - 1
	year += floorDiv(m, 12)
	m -= floorDiv(m, 12) * 12
	system := dateSystem(date1904)
	first, ok := system.Serial(year, time.Month(m+1), 1)
	if !ok {
		return 0, false
	}
	// Days are counted in serial numbers, which steps over 29 February 1900.
	serial := first + day - 1
	if serial < 0 || serial > system.MaxDay() {
		return 0, false
	}
	return float64(serial), true
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// daysInMonth is the length of a month as the 1900 date system has it, with 29
// days in February 1900.
func daysInMonth(y, m int) int {
	if y == 1900 && m == 2 {
		return 29
	}
	return time.Date(y, time.Month(m)+1, 0, 0, 0, 0, 0, time.UTC).Day()
}
