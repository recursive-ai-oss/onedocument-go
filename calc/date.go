package calc

import "time"

// Conversion between calendar dates and serial day numbers, only as far as
// formulas need it here.

const maxSerial = 2958465 // 9999-12-31 in the 1900 date system

// dateSerial returns the serial day of a date. Month and day may be out of
// range and roll over. In the 1900 system day 60 is the non-existent
// 29 February 1900, which Excel keeps.
func dateSerial(year, month, day int, date1904 bool) (float64, bool) {
	m := month - 1
	year += floorDiv(m, 12)
	m -= floorDiv(m, 12) * 12
	if year < -20000 || year > 20000 {
		return 0, false
	}
	first := civilDays(year, m+1, 1)
	var serial int
	if date1904 {
		serial = first - civilDays(1904, 1, 1) + day - 1
	} else {
		serial = first - civilDays(1899, 12, 31)
		if first >= civilDays(1900, 3, 1) {
			serial++
		}
		serial += day - 1
	}
	limit := maxSerial
	if date1904 {
		limit -= 1462
	}
	if serial < 0 || serial > limit {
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

// civilDays counts days since 1970-01-01 in the proleptic Gregorian calendar.
func civilDays(y, m, d int) int {
	return int(floorDiv64(time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC).Unix(), 86400))
}

func floorDiv64(a, b int64) int64 {
	q := a / b
	if a%b != 0 && a < 0 {
		q--
	}
	return q
}

func daysInMonth(y, m int) int {
	if y == 1900 && m == 2 {
		return 29
	}
	return time.Date(y, time.Month(m)+1, 0, 0, 0, 0, 0, time.UTC).Day()
}
