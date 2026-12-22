package numfmt

import (
	"math"
	"time"
)

// DateSystem says which day serial number zero is. The zero value is the
// 1900 system, the default of a workbook (ECMA-376 Part 1, 18.17.4).
type DateSystem uint8

const (
	// Date1900 counts 1900-01-01 as serial 1 and, as Excel does, has a
	// 1900-02-29 that never existed as serial 60. Serial 0 reads as
	// 1900-01-00. From serial 61 on the dates are the real ones.
	Date1900 DateSystem = iota
	// Date1904 counts 1904-01-01 as serial 0.
	Date1904
)

const (
	secondsPerDay = 24 * 60 * 60
	msPerDay      = secondsPerDay * 1000
)

var (
	epoch1899 = time.Date(1899, time.December, 30, 0, 0, 0, 0, time.UTC)
	epoch1904 = time.Date(1904, time.January, 1, 0, 0, 0, 0, time.UTC)
)

// MaxDay returns the serial number of 9999-12-31, the last date.
func (s DateSystem) MaxDay() int {
	if s == Date1904 {
		return 2957003
	}
	return 2958465
}

// Date returns the calendar date of a serial day number. It reports false
// below zero and past [DateSystem.MaxDay]. In the 1900 system day 0 is
// (1900, January, 0) and day 60 is (1900, February, 29).
func (s DateSystem) Date(day int) (year int, month time.Month, dom int, ok bool) {
	if day < 0 || day > s.MaxDay() {
		return 0, 0, 0, false
	}
	var t time.Time
	switch {
	case s == Date1904:
		t = epoch1904.AddDate(0, 0, day)
	case day == 0:
		return 1900, time.January, 0, true
	case day == 60:
		return 1900, time.February, 29, true
	case day < 60:
		t = epoch1899.AddDate(0, 0, day+1)
	default:
		t = epoch1899.AddDate(0, 0, day)
	}
	year, month, dom = t.Date()
	return year, month, dom, true
}

// Serial is the inverse of [DateSystem.Date]. It reports false for a date
// that does not exist in the system; it does not normalise months or days out
// of range.
func (s DateSystem) Serial(year int, month time.Month, dom int) (day int, ok bool) {
	if year < 1899 || year > 9999 || month < time.January || month > time.December {
		return 0, false
	}
	if s != Date1904 && year == 1900 {
		if month == time.January && dom == 0 {
			return 0, true
		}
		if month == time.February && dom == 29 {
			return 60, true
		}
	}
	t := time.Date(year, month, dom, 0, 0, 0, 0, time.UTC)
	if y, m, d := t.Date(); y != year || m != month || d != dom {
		return 0, false
	}
	epoch := epoch1899
	if s == Date1904 {
		epoch = epoch1904
	}
	day = int((t.Unix() - epoch.Unix()) / secondsPerDay)
	if s != Date1904 {
		if day <= 1 {
			return 0, false // before 1900-01-01
		}
		if day <= 60 {
			day--
		}
	}
	return day, day >= 0
}

// Weekday returns the day of the week Excel gives a serial day number. In the
// 1900 system the days before 1900-03-01 are one off the real calendar. A
// negative day is taken modulo seven.
func (s DateSystem) Weekday(day int) time.Weekday {
	shift := 6 // day 0 is a Saturday
	if s == Date1904 {
		shift = 5 // 1904-01-01 was a Friday
	}
	return time.Weekday(((day % 7) + 7 + shift) % 7)
}

// DateTime is a date and time of day as a workbook counts them. Unlike
// [time.Time] it can hold 1900-01-00 and 1900-02-29.
type DateTime struct {
	Year        int
	Month       time.Month
	Day         int
	Hour        int
	Minute      int
	Second      int
	Millisecond int
}

// DateTime returns the date and time of a serial number, rounded to the
// nearest millisecond. It reports false for a number that is negative, not a
// number, or past the last date.
func (s DateSystem) DateTime(serial float64) (DateTime, bool) {
	if !(serial >= 0 && serial < float64(s.MaxDay()+1)) {
		return DateTime{}, false
	}
	ms := int64(math.Round(serial * msPerDay))
	y, m, d, ok := s.Date(int(ms / msPerDay))
	if !ok {
		return DateTime{}, false
	}
	r := int(ms % msPerDay)
	return DateTime{y, m, d, r / 3600000, r / 60000 % 60, r / 1000 % 60, r % 1000}, true
}

// SerialDateTime returns the serial number of dt. It reports false if the
// date does not exist in the system or a time field is out of range.
func (s DateSystem) SerialDateTime(dt DateTime) (float64, bool) {
	day, ok := s.Serial(dt.Year, dt.Month, dt.Day)
	if !ok || dt.Hour < 0 || dt.Hour > 23 || dt.Minute < 0 || dt.Minute > 59 ||
		dt.Second < 0 || dt.Second > 59 || dt.Millisecond < 0 || dt.Millisecond > 999 {
		return 0, false
	}
	ms := ((dt.Hour*60+dt.Minute)*60+dt.Second)*1000 + dt.Millisecond
	return float64(day) + float64(ms)/msPerDay, true
}

// Time returns the serial number as a UTC time, rounded to the nearest
// millisecond. It reports false where [DateSystem.DateTime] does, and for the
// two days of the 1900 system that are not real dates.
func (s DateSystem) Time(serial float64) (time.Time, bool) {
	dt, ok := s.DateTime(serial)
	if !ok || s != Date1904 && dt.Year == 1900 && (dt.Day == 0 || dt.Month == time.February && dt.Day == 29) {
		return time.Time{}, false
	}
	return time.Date(dt.Year, dt.Month, dt.Day, dt.Hour, dt.Minute, dt.Second, dt.Millisecond*1e6, time.UTC), true
}

// FromTime returns the serial number of the date and clock reading of t in
// its own location. It reports false for a date before the system's first
// (1900-01-01 or 1904-01-01) or after 9999-12-31.
func (s DateSystem) FromTime(t time.Time) (float64, bool) {
	y, m, d := t.Date()
	day, ok := s.Serial(y, m, d)
	if !ok {
		return 0, false
	}
	h, mi, sec := t.Clock()
	ns := int64((h*60+mi)*60+sec)*1e9 + int64(t.Nanosecond())
	return float64(day) + float64(ns)/(secondsPerDay*1e9), true
}
