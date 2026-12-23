package numfmt

import (
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

// calendarDate is a day broken down in the calendar a section asks for.
type calendarDate struct {
	year, month, day int
}

// islamic converts a Gregorian date to the tabular Islamic (Hijri) calendar as
// spreadsheet programs count it: years of 354 days, with a leap day in years
// 2, 5, 7, 10, 13, 15, 18, 21, 24, 26 and 29 of each 30, from an epoch one day
// before the civil one.
func islamic(year int, month time.Month, day int) calendarDate {
	// The Julian day number of the Gregorian date.
	jd := int(time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Unix()/secondsPerDay) + 2440588
	days := jd - 1948439
	cycle, days := days/10631, days%10631
	// The days before year y of the cycle, counted from 0.
	before := func(y int) int { return 354*y + (11*y+15)/30 }
	y := days * 30 / 10631
	for y > 0 && before(y) > days {
		y--
	}
	for y < 29 && before(y+1) <= days {
		y++
	}
	days -= before(y)
	// Months of 30 and 29 days in turn; the leap day ends the last.
	m := min(2*days/59, 11)
	return calendarDate{year: 30*cycle + y + 1, month: m + 1, day: days - (59*m+1)/2 + 1}
}

var hijriMonths = [12]string{"Muharram", "Safar", "Rabi' I", "Rabi' II", "Jumada I", "Jumada II",
	"Rajab", "Sha'ban", "Ramadan", "Shawwal", "Dhu al-Qi'dah", "Dhu al-Hijjah"}

var hijriMonthsArabic = [12]string{"محرم", "صفر", "ربيع الأول", "ربيع الثاني", "جمادى الأولى", "جمادى الآخرة",
	"رجب", "شعبان", "رمضان", "شوال", "ذو القعدة", "ذو الحجة"}

type era struct {
	from                int // yyyymmdd of the first day
	year                int // Gregorian year of year 1
	letter, short, name string
}

var japaneseEras = [...]era{
	{20190501, 2019, "R", "令", "令和"},
	{19890108, 1989, "H", "平", "平成"},
	{19261225, 1926, "S", "昭", "昭和"},
	{19120730, 1912, "T", "大", "大正"},
	{0, 1868, "M", "明", "明治"},
}

// dateNumber writes a date or time field padded to width. Under [DBNum] a
// field of one or two codes that reaches ten is a place-value numeral.
func (w *writer) dateNumber(v, width int) {
	if x := w.places; width <= 2 && x != nil && x.ten != 0 && v >= 10 && v < 100 {
		// DBNum2 writes the leading one of the tens, DBNum1 does not.
		if v >= 20 || !x.bareTen {
			w.digit(byte(v / 10))
		}
		w.dst = utf8.AppendRune(w.dst, x.ten)
		if v%10 != 0 {
			w.digit(byte(v % 10))
		}
		return
	}
	w.padded(v, width)
}

// padded writes v digit by digit, with leading zeros up to width.
func (w *writer) padded(v, width int) {
	var buf [20]byte
	i := len(buf)
	for ; v > 0 || len(buf)-i < max(width, 1); v /= 10 {
		i--
		buf[i] = byte(v % 10)
	}
	for _, d := range buf[i:] {
		w.digit(d)
	}
}

// year writes a y or b field of n codes.
func (w *writer) year(year, n int) {
	if n <= 2 {
		// Under [DBNum2] the two digits are a place-value numeral.
		w.dateNumber(year%100, 2)
	} else {
		w.padded(year, 4)
	}
}

// count writes an elapsed total, which may exceed what an integer holds.
func (w *writer) count(total float64, width int) {
	d := toDecimal(total)
	for i := d.intLen(); i < width; i++ {
		w.digit(0)
	}
	for i := range d.intLen() {
		w.digit(d.at(i))
	}
}

// date writes a date or time section.
func (w *writer) date(s *section, abs float64, neg, sign bool) Status {
	if s.system != 0 {
		code := w.sep.LongDate
		if s.system == 2 {
			code = w.sep.LongTime
		}
		f := systemFormat(code)
		if f == nil || f.sections[0].kind != kindDate || f.sections[0].system != 0 {
			return NotRepresentable // a custom locale with an unusable pattern
		}
		s = &f.sections[0]
	}
	sys := w.o.DateSystem
	minus := neg && sign
	var total, day, secOfDay, frac int64
	if s.onlyElapsed {
		// A lone [h], [m] or [s] is a plain count with no range limit:
		// whole seconds first, then cut to the unit.
		seconds := math.Round(abs * secondsPerDay)
		if math.IsInf(seconds, 0) {
			return NotRepresentable
		}
		for i := range s.toks {
			switch t := &s.toks[i]; t.kind {
			case tokElapsed:
				v := math.Floor(seconds / float64(elapsedUnit(t.ch)))
				if minus && v != 0 {
					w.dst = append(w.dst, '-')
				}
				w.count(v, t.n)
			default:
				w.common(t)
			}
		}
		return OK
	}
	// Negative times exist only in the 1904 system, where Excel shows them
	// with a minus sign.
	if neg && sys != Date1904 || !(abs < float64(sys.MaxDay()+1)) {
		return OutOfRange
	}
	// Round to the millisecond, then to the precision the code shows.
	ms := int64(math.Round(abs * msPerDay))
	perSecond := int64(1)
	for range s.fracSec {
		perSecond *= 10
	}
	step := 1000 / perSecond
	units := (ms + step/2) / step
	total, frac = units/perSecond, units%perSecond
	day, secOfDay = total/secondsPerDay, total%secondsPerDay
	y, m, d, ok := sys.Date(int(day))
	if !ok {
		return OutOfRange
	}
	if minus && total+frac != 0 {
		w.dst = append(w.dst, '-')
	}
	cal := calendarDate{y, int(m), d}
	hijri := s.hijri || s.tag.calendar == calHijri
	if hijri {
		cal = islamic(y, m, d)
	}
	hour := int(secOfDay / 3600)
	for i := range s.toks {
		t := &s.toks[i]
		switch t.kind {
		case tokYear:
			year := cal.year
			switch s.tag.calendar {
			case calThai:
				year += 543
			case calKorean:
				year += 2333
			}
			w.year(year, t.n)
		case tokBuddhist:
			// Under a locale tag without the Thai calendar b is the
			// Gregorian year.
			year := cal.year
			if !s.tag.present || s.tag.calendar == calThai {
				year += 543
			}
			w.year(year, t.n)
		case tokEraYear, tokEra:
			w.era(s, t, cal)
		case tokMonth:
			name := ""
			switch {
			case t.n <= 2:
				w.dateNumber(cal.month, t.n)
				continue
			case hijri && w.loc.LCID&0x3ff == 0x01:
				name = hijriMonthsArabic[cal.month-1]
			case hijri:
				name = hijriMonths[cal.month-1]
			case t.n == 3:
				name = w.loc.MonthsShort[cal.month-1]
			default:
				name = w.loc.Months[cal.month-1]
			}
			if t.n == 5 && name != "" {
				_, size := utf8.DecodeRuneInString(name)
				name = name[:size]
			}
			w.dst = append(w.dst, name...)
		case tokDay:
			switch t.n {
			case 3:
				w.dst = append(w.dst, w.loc.DaysShort[sys.Weekday(int(day))]...)
			case 4:
				w.dst = append(w.dst, w.loc.Days[sys.Weekday(int(day))]...)
			default:
				w.dateNumber(cal.day, t.n)
			}
		case tokHour:
			h := hour
			if s.ampm {
				h = (h+11)%12 + 1
			}
			w.dateNumber(h, t.n)
		case tokMinute:
			w.dateNumber(int(secOfDay/60%60), t.n)
		case tokSecond:
			w.dateNumber(int(secOfDay%60), t.n)
		case tokElapsed:
			w.count(float64(total/elapsedUnit(t.ch)), t.n)
		case tokFracSec:
			w.dst = append(w.dst, w.sep.Decimal...)
			v, p := frac, perSecond
			for range t.n {
				p /= 10
				w.digit(byte(v / max(p, 1) % 10))
			}
		case tokAMPM:
			w.ampm(s, t, hour >= 12)
		default:
			w.common(t)
		}
	}
	return OK
}

func elapsedUnit(ch byte) int64 {
	switch ch {
	case 'h':
		return 3600
	case 'm':
		return 60
	}
	return 1
}

// era writes the e and g codes.
func (w *writer) era(s *section, t *token, cal calendarDate) {
	calendar := s.tag.calendar
	lcid := s.tag.lcid
	if !s.tag.present {
		lcid = w.sep.LCID
	}
	if calendar == calDefault && lcid&0x3ff == 0x11 {
		calendar = calJapanese
	}
	year, letter, short, name := cal.year, "", "", ""
	switch calendar {
	case calJapanese:
		date := cal.year*10000 + cal.month*100 + cal.day
		for _, e := range japaneseEras {
			if date >= e.from {
				year, letter, short, name = cal.year-e.year+1, e.letter, e.short, e.name
				break
			}
		}
	case calTaiwan:
		year, letter, short, name = cal.year-1911, "民國", "民國", "民國"
	case calKorean:
		year, letter, short, name = cal.year+2333, "단기", "단기", "단기"
	case calThai:
		year += 543
	}
	if t.kind == tokEra {
		switch t.n {
		case 1:
			w.dst = append(w.dst, letter...)
		case 2:
			w.dst = append(w.dst, short...)
		default:
			w.dst = append(w.dst, name...)
		}
		return
	}
	if year == 1 && s.tag.gannen {
		w.dst = append(w.dst, "元"...)
		return
	}
	w.dateNumber(year, min(t.n, 2))
}

func (w *writer) ampm(s *section, t *token, pm bool) {
	if t.ch == 'w' {
		am, p, _ := strings.Cut(t.s, "/")
		if pm {
			am = p
		}
		w.dst = append(w.dst, am...)
		return
	}
	// Untagged A/P shows the letter as written; under a locale tag it shows
	// the locale's whole word, as AM/PM always does.
	if t.ch == 'a' && !s.tag.present {
		i := 0
		if pm {
			i = 2
		}
		w.dst = append(w.dst, t.s[i])
		return
	}
	word, fallback := w.loc.AM, "AM"
	if pm {
		word, fallback = w.loc.PM, "PM"
	}
	if word == "" {
		word = fallback
	}
	w.dst = append(w.dst, word...)
}
