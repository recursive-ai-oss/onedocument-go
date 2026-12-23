package calc

import (
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/numfmt"
)

// NumberContext holds what conversion of text to a number depends on.
type NumberContext struct {
	// Now supplies the year of a date written without one. The zero time
	// means the current time.
	Now time.Time
	// Date1904 selects the 1904 date system for dates.
	Date1904 bool
	// Locale supplies the decimal and thousands separators of numbers; nil
	// is US English. Dates and currency are read as in US English either way.
	Locale *numfmt.Locale
}

// ToNumber converts a scalar to a number as an arithmetic operator does:
// blank is 0, TRUE is 1, and text is read by [ParseNumber]. A text that is
// not a number gives #VALUE!, an error gives its own code, and arrays,
// references and lambdas give #VALUE!.
func ToNumber(v Value, ctx NumberContext) (float64, ErrorCode) {
	switch v.kind {
	case KindBlank, KindNumber, KindBool:
		return v.num, 0
	case KindText:
		if f, ok := ParseNumber(v.str, ctx); ok {
			return f, 0
		}
		return 0, ErrorValueError
	case KindError:
		return 0, v.code
	}
	return 0, ErrorValueError
}

// ToBool converts a scalar to a logical value: blank is FALSE, a number is
// TRUE unless zero, and the texts "TRUE" and "FALSE" are read in any case.
// Other text and non-scalars give #VALUE!.
func ToBool(v Value) (bool, ErrorCode) {
	switch v.kind {
	case KindBlank, KindNumber, KindBool:
		return v.num != 0, 0
	case KindText:
		if strings.EqualFold(v.str, "TRUE") {
			return true, 0
		}
		if strings.EqualFold(v.str, "FALSE") {
			return false, 0
		}
	case KindError:
		return false, v.code
	}
	return false, ErrorValueError
}

// ToText converts a scalar to text as the & operator does: blank is empty,
// numbers are written by [FormatNumber] and logical values as TRUE or FALSE.
// An error gives its code; non-scalars give #VALUE!.
func ToText(v Value) (string, ErrorCode) {
	switch v.kind {
	case KindBlank:
		return "", 0
	case KindText:
		return v.str, 0
	case KindNumber:
		return FormatNumber(v.num), 0
	case KindBool:
		if v.num != 0 {
			return "TRUE", 0
		}
		return "FALSE", 0
	case KindError:
		return "", v.code
	}
	return "", ErrorValueError
}

// FormatNumber writes a number as Excel turns it into text: at most 15
// significant digits, plain notation from 1E-18 to below 1E+20 as long as at
// most 18 decimals are needed, and scientific notation such as 1.5E+20
// otherwise.
func FormatNumber(f float64) string {
	if f == 0 {
		return "0"
	}
	if f == math.Trunc(f) && f > -1e15 && f < 1e15 {
		return strconv.FormatInt(int64(f), 10)
	}
	var buf [32]byte
	sci := strconv.AppendFloat(buf[:0], f, 'e', 14, 64)
	var out [48]byte
	res := out[:0]
	if sci[0] == '-' {
		res = append(res, '-')
		sci = sci[1:]
	}
	e := len(sci) - 1
	for sci[e] != 'e' {
		e--
	}
	exp, _ := strconv.Atoi(string(sci[e+1:]))
	var digits [16]byte
	d := append(digits[:0], sci[0])
	d = append(d, sci[2:e]...)
	for len(d) > 1 && d[len(d)-1] == '0' {
		d = d[:len(d)-1]
	}
	decimals := len(d) - 1 - exp
	switch {
	case exp >= 20 || (exp < 0 && decimals > 18):
		res = append(res, d[0])
		if len(d) > 1 {
			res = append(res, '.')
			res = append(res, d[1:]...)
		}
		res = append(res, 'E')
		if exp < 0 {
			res = append(res, '-')
			exp = -exp
		} else {
			res = append(res, '+')
		}
		if exp < 10 {
			res = append(res, '0')
		}
		res = strconv.AppendInt(res, int64(exp), 10)
	case exp < 0:
		res = append(res, '0', '.')
		for range -exp - 1 {
			res = append(res, '0')
		}
		res = append(res, d...)
	default:
		for i := range exp + 1 {
			if i < len(d) {
				res = append(res, d[i])
			} else {
				res = append(res, '0')
			}
		}
		if len(d) > exp+1 {
			res = append(res, '.')
			res = append(res, d[exp+1:]...)
		}
	}
	return string(res)
}

// textLen counts the UTF-16 code units of s, which is how Excel measures
// text.
func textLen(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xFFFF {
			n++
		}
	}
	if !utf8.ValidString(s) {
		return len(s)
	}
	return n
}

// ParseNumber reads text as Excel does when a formula needs a number from it,
// with en-US conventions unless ctx names other separators: plain and scientific numbers, thousands separators,
// percent, a leading dollar sign, negative numbers in parentheses, fractions
// written after a whole number ("1 1/2"), dates, times and a date followed by
// a time. Surrounding spaces are ignored.
func ParseNumber(s string, ctx NumberContext) (float64, bool) {
	if len(s) > 255 {
		return 0, false
	}
	s = strings.Trim(s, " ")
	if s == "" {
		return 0, false
	}
	amount, ok := s, true
	if l := ctx.Locale; l != nil && l.Decimal != "." {
		amount, ok = invariantAmount(s, l)
	}
	if ok {
		if f, ok := parseAmount(amount); ok {
			return f, true
		}
	}
	return parseDateTime(s, ctx)
}

// invariantAmount rewrites a number written with the separators of l, which
// has a decimal separator that is not a point, into the form with a point and
// commas. It reports false for text holding a point or comma that is neither
// separator of l.
func invariantAmount(s string, l *numfmt.Locale) (string, bool) {
	decimal, _ := utf8.DecodeRuneInString(l.Decimal)
	group, _ := utf8.DecodeRuneInString(l.Group)
	// A no-break space that groups digits is often typed as a plain one.
	spaced := group == '\u00a0' || group == '\u202f'
	var b strings.Builder
	for i, r := range s {
		switch {
		case r == decimal:
			b.WriteByte('.')
		case r == group || spaced && (r == '\u00a0' || r == '\u202f' || r == ' ' && threeDigits(s[i+1:])):
			b.WriteByte(',')
		case r == '.' || r == ',':
			return "", false
		default:
			b.WriteRune(r)
		}
	}
	return b.String(), true
}

func threeDigits(s string) bool {
	return len(s) >= 3 && isDigit(s[0]) && isDigit(s[1]) && isDigit(s[2]) && (len(s) == 3 || !isDigit(s[3]))
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// parseAmount reads numbers, percentages, currency amounts and fractions.
func parseAmount(s string) (float64, bool) {
	neg, percent, currency, paren := false, false, false, false
	sign := false
	// Decorations before the digits: sign, currency, parenthesis, percent.
prefix:
	for s != "" {
		switch s[0] {
		case '+', '-':
			if sign || paren {
				return 0, false
			}
			sign = true
			neg = s[0] == '-'
		case '$':
			if currency {
				return 0, false
			}
			currency = true
		case '(':
			if paren || sign {
				return 0, false
			}
			paren = true
		case '%':
			if percent {
				return 0, false
			}
			percent = true
		case ' ':
		default:
			break prefix
		}
		s = s[1:]
	}
	closed := false
suffix:
	for s != "" {
		switch s[len(s)-1] {
		case ')':
			if !paren || closed {
				return 0, false
			}
			closed = true
		case '%':
			if percent {
				return 0, false
			}
			percent = true
		case ' ':
		default:
			break suffix
		}
		s = s[:len(s)-1]
	}
	if paren != closed || s == "" || (percent && currency) {
		return 0, false
	}
	if paren {
		neg = true
	}
	var v float64
	if i := strings.IndexByte(s, '/'); i >= 0 {
		if percent || currency {
			return 0, false
		}
		// Whole number, space, numerator/denominator.
		sp := strings.IndexByte(s, ' ')
		if sp < 0 || sp > i {
			return 0, false
		}
		whole, ok1 := parseUint(s[:sp], 15)
		num, ok2 := parseUint(strings.TrimLeft(s[sp:i], " "), 5)
		den, ok3 := parseUint(s[i+1:], 5)
		if !ok1 || !ok2 || !ok3 || den == 0 || num > 32767 || den > 32767 {
			return 0, false
		}
		v = whole + num/den
	} else {
		var ok bool
		v, ok = parseGrouped(s)
		if !ok {
			return 0, false
		}
	}
	if percent {
		v /= 100
	}
	if neg {
		v = -v
	}
	if v < smallestNormal && v > -smallestNormal {
		v = 0
	}
	return v, !math.IsInf(v, 0)
}

func parseUint(s string, max int) (float64, bool) {
	if s == "" || len(s) > max {
		return 0, false
	}
	n := 0.0
	for i := range len(s) {
		if !isDigit(s[i]) {
			return 0, false
		}
		n = float64(n*10) + float64(s[i]-'0')
	}
	return n, true
}

// parseGrouped reads an unsigned decimal number whose integer part may hold
// thousands separators every three digits.
func parseGrouped(s string) (float64, bool) {
	buf := make([]byte, 0, 32)
	i, digits, group := 0, 0, -1
	for i < len(s) && (isDigit(s[i]) || s[i] == ',') {
		if s[i] == ',' {
			// The first group has no upper length; later ones at least three.
			if digits == 0 || (group >= 0 && group < 3) {
				return 0, false
			}
			group = 0
		} else {
			buf = append(buf, s[i])
			digits++
			if group >= 0 {
				group++
			}
		}
		i++
	}
	if group >= 0 && group < 3 {
		return 0, false
	}
	if i < len(s) && s[i] == '.' {
		buf = append(buf, '.')
		i++
		for i < len(s) && isDigit(s[i]) {
			buf = append(buf, s[i])
			digits++
			i++
		}
	}
	if digits == 0 {
		return 0, false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		buf = append(buf, 'e')
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			buf = append(buf, s[i])
			i++
		}
		n := 0
		for i < len(s) && isDigit(s[i]) {
			buf = append(buf, s[i])
			i++
			n++
		}
		if n == 0 {
			return 0, false
		}
	}
	if i != len(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(string(buf), 64)
	if err != nil && (math.IsInf(f, 0) || f != 0) {
		return 0, false
	}
	return f, true
}

var monthNames = [...]string{"january", "february", "march", "april", "may", "june", "july",
	"august", "september", "october", "november", "december"}

func monthByName(s string) int {
	if len(s) < 3 {
		return 0
	}
	for i, m := range monthNames {
		if len(s) <= len(m) && strings.EqualFold(s, m[:len(s)]) && (len(s) == 3 || len(s) == len(m) || (i == 8 && len(s) == 4)) {
			return i + 1
		}
	}
	return 0
}

// parseDateTime reads a date, a time, or a date and a time.
func parseDateTime(s string, ctx NumberContext) (float64, bool) {
	// Split off a trailing time: the first colon marks the hour field.
	datePart, timePart := s, ""
	if c := strings.IndexByte(s, ':'); c >= 0 {
		start := c
		for start > 0 && isDigit(s[start-1]) {
			start--
		}
		datePart, timePart = strings.TrimRight(s[:start], " "), s[start:]
	} else if l := strings.ToLower(s); strings.HasSuffix(l, "am") || strings.HasSuffix(l, "pm") ||
		strings.HasSuffix(l, " a") || strings.HasSuffix(l, " p") {
		start := strings.LastIndexByte(strings.TrimRight(s[:len(s)-2], " "), ' ') + 1
		datePart, timePart = strings.TrimRight(s[:start], " "), s[start:]
	}
	var v float64
	if datePart != "" {
		d, ok := parseDate(datePart, ctx)
		if !ok {
			return 0, false
		}
		v = d
	}
	if timePart != "" {
		t, ok := parseTime(timePart)
		if !ok || (datePart != "" && t >= 1) {
			return 0, false
		}
		v += t
	}
	return v, datePart != "" || timePart != ""
}

// parseTime reads h:mm, h:mm:ss with a fraction, an optional AM or PM, or an
// hour followed by AM or PM.
func parseTime(s string) (float64, bool) {
	half := -1
	l := strings.ToLower(s)
	for _, m := range [...]string{"am", "pm", "a", "p"} {
		if strings.HasSuffix(l, m) {
			rest := l[:len(l)-len(m)]
			if !strings.HasSuffix(rest, " ") {
				return 0, false
			}
			l = strings.TrimRight(rest, " ")
			half = 0
			if m[0] == 'p' {
				half = 1
			}
			break
		}
	}
	parts := strings.Split(l, ":")
	if len(parts) > 3 || (len(parts) == 1 && half < 0) {
		return 0, false
	}
	var h, m, sec float64
	h, ok := parseUint(parts[0], 4)
	if !ok {
		return 0, false
	}
	switch len(parts) {
	case 2:
		if i := strings.IndexByte(parts[1], '.'); i >= 0 {
			// minutes:seconds.fraction
			mm, ok1 := parseUint(parts[1][:i], 4)
			frac, ok2 := parseGrouped("0" + parts[1][i:])
			if !ok1 || !ok2 || half >= 0 {
				return 0, false
			}
			h, m, sec = 0, h, mm+frac
		} else {
			m, ok = parseUint(parts[1], 4)
			if !ok {
				return 0, false
			}
		}
	case 3:
		m, ok = parseUint(parts[1], 4)
		if !ok || strings.ContainsAny(parts[2], ",eE+-") {
			return 0, false
		}
		sec, ok = parseGrouped(parts[2])
		if !ok {
			return 0, false
		}
	}
	if half >= 0 {
		if h > 12 || m >= 60 || sec >= 60 {
			return 0, false
		}
		h = float64(int(h)%12 + 12*half)
	}
	// Excel lets one field exceed its range ("25:00", "0:90"), not two.
	over := 0
	if h >= 24 {
		over++
	}
	if m >= 60 {
		over++
	}
	if sec >= 60 {
		over++
	}
	if over > 1 || h > 9999 || m > 9999 || sec >= 10000 {
		return 0, false
	}
	return (float64(h*3600) + float64(m*60) + sec) / 86400, true
}

// parseDate reads the en-US date spellings.
func parseDate(s string, ctx NumberContext) (float64, bool) {
	type field struct {
		n      int
		digits int
		month  int
	}
	var f [3]field
	var seps [3]byte
	n := 0
	for i := 0; i < len(s); {
		if n == 3 {
			return 0, false
		}
		start := i
		switch {
		case isDigit(s[i]):
			for i < len(s) && isDigit(s[i]) {
				i++
			}
			if i-start > 4 {
				return 0, false
			}
			v, _ := strconv.Atoi(s[start:i])
			f[n] = field{n: v, digits: i - start}
		default:
			for i < len(s) && (s[i]|0x20) >= 'a' && (s[i]|0x20) <= 'z' {
				i++
			}
			m := monthByName(s[start:i])
			if m == 0 {
				return 0, false
			}
			f[n] = field{month: m}
		}
		n++
		if i >= len(s) {
			break
		}
		var sep byte
		for i < len(s) && (s[i] == ' ' || s[i] == '/' || s[i] == '-' || s[i] == ',' || s[i] == '.') {
			if s[i] != ' ' {
				if sep != 0 && sep != ' ' {
					return 0, false
				}
				sep = s[i]
			} else if sep == 0 {
				sep = ' '
			}
			i++
		}
		if sep == '.' && f[n-1].month == 0 {
			return 0, false
		}
		if i >= len(s) {
			return 0, false
		}
		if sep == 0 {
			sep = ' ' // "2Jan2020"
		}
		seps[n-1] = sep
	}
	now := ctx.Now
	if now.IsZero() {
		now = time.Now()
	}
	year := func(x field) (int, bool) {
		switch {
		case x.month != 0:
			return 0, false
		case x.digits <= 2 && x.n < 30:
			return 2000 + x.n, true
		case x.digits <= 2:
			return 1900 + x.n, true
		case x.digits == 4 && x.n >= 1900:
			return x.n, true
		}
		return 0, false
	}
	var y, m, d int
	ok := true
	numericSep := func(c byte) bool { return c == '/' || c == '-' }
	switch {
	case n == 3 && f[0].month == 0 && f[1].month == 0 && f[2].month == 0:
		if !numericSep(seps[0]) || seps[0] != seps[1] {
			return 0, false
		}
		if f[0].digits == 4 { // year-month-day
			y, ok = year(f[0])
			m, d = f[1].n, f[2].n
		} else {
			y, ok = year(f[2])
			m, d = f[0].n, f[1].n
		}
	case n == 3 && f[0].month != 0: // Jan 2, 2020
		m, d = f[0].month, f[1].n
		y, ok = year(f[2])
		ok = ok && f[1].month == 0 && seps[1] != '.'
	case n == 3 && f[1].month != 0: // 2-Jan-2020
		m, d = f[1].month, f[0].n
		y, ok = year(f[2])
		ok = ok && f[0].month == 0
	case n == 2 && f[0].month != 0 && f[1].month == 0: // Jan 2, or Jan 2020
		m = f[0].month
		if f[1].n >= 1 && f[1].n <= daysInMonth(now.Year(), m) && f[1].digits <= 2 {
			y, d = now.Year(), f[1].n
		} else {
			y, ok = year(f[1])
			d = 1
		}
	case n == 2 && f[1].month != 0 && f[0].month == 0: // 2-Jan, or 2020-Jan
		m = f[1].month
		if f[0].digits <= 2 && f[0].n >= 1 && f[0].n <= daysInMonth(now.Year(), m) {
			y, d = now.Year(), f[0].n
		} else {
			y, ok = year(f[0])
			d = 1
		}
	case n == 2 && f[0].month == 0 && f[1].month == 0 && numericSep(seps[0]): // 1/2, or 1/2020
		m = f[0].n
		if m < 1 || m > 12 || f[0].digits > 2 {
			return 0, false
		}
		if f[1].digits <= 2 && f[1].n >= 1 && f[1].n <= daysInMonth(now.Year(), m) {
			y, d = now.Year(), f[1].n
		} else {
			y, ok = year(f[1])
			d = 1
		}
	default:
		return 0, false
	}
	if !ok || m < 1 || m > 12 || d < 1 || d > daysInMonth(y, m) {
		return 0, false
	}
	return dateSerial(y, m, d, ctx.Date1904)
}
