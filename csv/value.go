package csv

import (
	"math"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/numfmt"
)

// Kind says what a field was read as.
type Kind uint8

// The kinds of value.
const (
	EmptyValue Kind = iota
	TextValue
	NumberValue
	DateValue
	DateTimeValue
	TimeValue
	PercentValue
	BooleanValue
	ErrorValue
)

var kindNames = [...]string{"empty", "text", "number", "date", "datetime", "time", "percent", "boolean", "error"}

// String returns the kind in lower case.
func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return "unknown"
}

// Value is a field as a spreadsheet would hold it.
type Value struct {
	Kind Kind
	// Number is the value of a number, a percentage (as a fraction), a date or
	// a time (as a serial number of the parser's date system).
	Number float64
	Bool   bool
	// Text is the field itself for text, and the code of an error.
	Text string
	// Format is the number format code Excel gives the cell; "" is General.
	Format string
}

// ValueParser types fields as Excel types them when it opens a delimited file.
// The zero value reads numbers, dates, times, percentages, currency, booleans
// and errors with en-US conventions, and keeps as text what Excel would
// silently change: whole numbers with a leading zero or more than 15 digits.
// Dates written without a year stay text, since the clock is never read, and
// so do formulas.
type ValueParser struct {
	// NoInference keeps every field as text.
	NoInference bool
	// NoDates keeps dates and times as text.
	NoDates bool
	// DropLeadingZeros reads "007" as 7, as Excel does.
	DropLeadingZeros bool
	// RoundLongNumbers reads numbers of more than 15 digits keeping 15, as
	// Excel does, instead of leaving whole ones as text.
	RoundLongNumbers bool
	// DefaultYear is the year of a date written without one; 0 leaves such a
	// date as text.
	DefaultYear int
	// TwoDigitYearPivot is the first two-digit year read as 19xx; years below
	// it are 20xx. 0 means 50.
	TwoDigitYearPivot int
	// DateSystem gives the serial numbers of dates.
	DateSystem numfmt.DateSystem
	// Locale gives the separators, names and date order; nil is US English.
	Locale *numfmt.Locale
}

var enUS = func() *numfmt.Locale {
	l, _ := numfmt.LocaleByName("en-US")
	return l
}()

var errorCodes = []string{"#N/A", "#DIV/0!", "#VALUE!", "#REF!", "#NAME?", "#NUM!", "#NULL!", "#SPILL!", "#CALC!", "#GETTING_DATA"}

// Parse returns what s would be in a cell.
func (p *ValueParser) Parse(s string) Value {
	text := Value{Kind: TextValue, Text: s}
	switch {
	case s == "":
		return Value{}
	case p.NoInference:
		return text
	case strings.EqualFold(s, "TRUE"):
		return Value{Kind: BooleanValue, Bool: true}
	case strings.EqualFold(s, "FALSE"):
		return Value{Kind: BooleanValue}
	}
	if s[0] == '#' {
		for _, code := range errorCodes {
			if strings.EqualFold(s, code) {
				return Value{Kind: ErrorValue, Text: code}
			}
		}
		return text
	}
	t := strings.Trim(s, " ")
	if t == "" || len(t) > 255 {
		return text
	}
	l := p.Locale
	if l == nil {
		l = enUS
	}
	if v, ok := p.number(t, l); ok {
		return v
	}
	if !p.NoDates {
		if v, ok := p.moment(t, l); ok {
			return v
		}
	}
	return text
}

// number reads a number, with its sign, currency symbol, parentheses, digit
// groups, exponent and percent sign.
func (p *ValueParser) number(t string, l *numfmt.Locale) (Value, bool) {
	var currency, percent bool
	negative := false
	signs := 0
	sign := func() {
		for signs < 2 && len(t) > 0 && (t[0] == '-' || t[0] == '+') {
			negative = negative != (t[0] == '-')
			t = strings.TrimLeft(t[1:], " ")
			signs++
		}
	}
	if len(t) > 2 && t[0] == '(' && t[len(t)-1] == ')' {
		negative, signs = true, 2
		t = strings.Trim(t[1:len(t)-1], " ")
	}
	sign()
	if l.Currency != "" && !l.CurrencyAfter && strings.HasPrefix(t, l.Currency) {
		currency, t = true, strings.TrimLeft(t[len(l.Currency):], " ")
		sign()
	}
	if strings.HasPrefix(t, "%") {
		percent, t = true, strings.TrimLeft(t[1:], " ")
	}
	if !percent && strings.HasSuffix(t, "%") {
		percent, t = true, strings.TrimRight(t[:len(t)-1], " ")
	}
	if l.Currency != "" && l.CurrencyAfter && strings.HasSuffix(t, l.Currency) {
		currency, t = true, strings.TrimRight(t[:len(t)-len(l.Currency)], " ")
	}

	// The mantissa: digits in groups, a decimal separator, more digits.
	var whole, fraction []byte
	grouped, decimals := false, false
	group, decimal := l.Group, l.Decimal
	first, run := -1, 0
	i := 0
	for i < len(t) {
		c := t[i]
		switch {
		case c >= '0' && c <= '9':
			if decimals {
				fraction = append(fraction, c)
			} else {
				whole = append(whole, c)
				run++
			}
			i++
			continue
		case !decimals && decimal != "" && strings.HasPrefix(t[i:], decimal):
			decimals = true
			i += len(decimal)
			continue
		case !decimals && group != "" && strings.HasPrefix(t[i:], group):
			if !grouped {
				first = run
				if run < 1 || run > 3 || whole[0] == '0' {
					return Value{}, false
				}
			} else if run < 3 {
				return Value{}, false
			}
			grouped, run = true, 0
			i += len(group)
			continue
		}
		break
	}
	if len(whole)+len(fraction) == 0 || grouped && (first < 0 || run < 3) {
		return Value{}, false
	}
	exponent, scientific := 0, false
	if i < len(t) && (t[i] == 'e' || t[i] == 'E') {
		j, down := i+1, false
		if j < len(t) && (t[j] == '+' || t[j] == '-') {
			down = t[j] == '-'
			j++
		}
		k := j
		for ; k < len(t) && t[k] >= '0' && t[k] <= '9'; k++ {
			exponent = min(exponent*10+int(t[k]-'0'), 100000)
		}
		if k == j {
			return Value{}, false
		}
		if down {
			exponent = -exponent
		}
		scientific, i = true, k
	}
	if i != len(t) {
		return Value{}, false
	}
	plain := !decimals && !scientific && !grouped && !currency && !percent
	if plain && !p.DropLeadingZeros && len(whole) > 1 && whole[0] == '0' && strings.Trim(string(whole), "0") != "" {
		return Value{}, false
	}
	if plain && !p.RoundLongNumbers && len(strings.TrimLeft(string(whole), "0")) > 15 {
		return Value{}, false
	}
	// Excel keeps 15 significant digits and drops the rest.
	digits := append(whole, fraction...)
	significant := 0
	for k, c := range digits {
		if c != '0' || significant > 0 {
			if significant++; significant > 15 {
				digits[k] = '0'
			}
		}
	}
	number := string(digits) + "e" + strconv.Itoa(exponent-len(fraction))
	v, err := strconv.ParseFloat(number, 64)
	if err != nil && v != 0 || math.IsInf(v, 0) || v > 9.99999999999999e307 || v != 0 && v < 2.2250738585072014e-308 {
		return Value{}, false
	}
	if v == 0 && strings.Trim(string(digits), "0") != "" {
		return Value{}, false
	}
	if negative && v != 0 {
		v = -v
	}
	out := Value{Kind: NumberValue, Number: v}
	two := ""
	if decimals {
		two = ".00"
	}
	switch {
	case percent:
		out.Number /= 100
		if scientific {
			break
		}
		out.Kind, out.Format = PercentValue, "0"+two+"%"
	case currency:
		n := "#,##0" + two
		if l.CurrencyAfter {
			n += ` "` + l.Currency + `"`
			out.Format = n + ";[Red]-" + n
		} else {
			symbol := l.Currency
			if symbol != "$" {
				symbol = `"` + symbol + `"`
			}
			n = symbol + n
			out.Format = n + "_);[Red](" + n + ")"
		}
	case scientific:
		out.Format = "0.00E+00"
	case grouped:
		out.Format = "#,##0" + two
	}
	return out, true
}

// moment reads a date, a time, or a date and a time separated by a space.
func (p *ValueParser) moment(t string, l *numfmt.Locale) (Value, bool) {
	if v, ok := p.date(t, l); ok {
		return v, true
	}
	if v, ok := clock(t, l); ok {
		return v, true
	}
	for i := 1; i < len(t)-1; i++ {
		if t[i] != ' ' {
			continue
		}
		d, ok := p.date(t[:i], l)
		if !ok {
			continue
		}
		c, ok := clock(t[i+1:], l)
		if ok && c.Number < 1 {
			return Value{Kind: DateTimeValue, Number: d.Number + c.Number, Format: l.ShortDate + " h:mm"}, true
		}
	}
	return Value{}, false
}

// clock reads h:mm, h:mm:ss and m:ss.0, with AM or PM after a space.
func clock(t string, l *numfmt.Locale) (Value, bool) {
	half := 0 // 1 is AM, 2 is PM
	if i := strings.LastIndexByte(t, ' '); i > 0 {
		m := t[i+1:]
		switch {
		case strings.EqualFold(m, "A") || strings.EqualFold(m, "AM") || l.AM != "" && strings.EqualFold(m, l.AM):
			half = 1
		case strings.EqualFold(m, "P") || strings.EqualFold(m, "PM") || l.PM != "" && strings.EqualFold(m, l.PM):
			half = 2
		default:
			return Value{}, false
		}
		t = t[:i]
	}
	parts := strings.Split(t, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return Value{}, false
	}
	fraction := -1.0
	last := parts[len(parts)-1]
	if whole, frac, ok := strings.Cut(last, "."); ok {
		if _, ok := digits(frac, 1, 9); !ok {
			return Value{}, false
		}
		fraction, _ = strconv.ParseFloat("0."+frac, 64)
		parts[len(parts)-1] = whole
	}
	n := [3]int{}
	for i, s := range parts {
		if s == "" && i == 1 && len(parts) == 2 && fraction < 0 {
			continue // "1:" is one o'clock
		}
		v, ok := digits(s, 1, 4)
		if !ok {
			return Value{}, false
		}
		n[i] = v
	}
	out := Value{Kind: TimeValue}
	var seconds float64
	if fraction >= 0 && len(parts) == 2 {
		// Minutes and seconds.
		if half != 0 || n[1] > 59 || n[0] > 9999 {
			return Value{}, false
		}
		seconds, out.Format = float64(n[0]*60+n[1])+fraction, "mm:ss.0"
	} else {
		if n[1] > 59 || n[2] > 59 {
			return Value{}, false
		}
		h := n[0]
		if half != 0 {
			if h > 12 {
				return Value{}, false
			}
			h %= 12
			if half == 2 {
				h += 12
			}
		}
		seconds = float64(h*3600 + n[1]*60 + n[2])
		switch {
		case fraction >= 0:
			seconds, out.Format = seconds+fraction, "mm:ss.0"
		case h >= 24:
			out.Format = "[h]:mm:ss"
		default:
			out.Format = "h:mm"
			if len(parts) == 3 {
				out.Format = "h:mm:ss"
			}
			if half != 0 {
				out.Format += " AM/PM"
			}
		}
	}
	out.Number = seconds / 86400
	return out, true
}

func digits(s string, least, most int) (int, bool) {
	if len(s) < least || len(s) > most {
		return 0, false
	}
	n := 0
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
	}
	return n, true
}

func monthName(s string, l *numfmt.Locale) (int, bool) {
	for i := range 12 {
		if strings.EqualFold(s, l.Months[i]) || strings.EqualFold(s, strings.TrimSuffix(l.MonthsShort[i], ".")) {
			return i + 1, true
		}
	}
	if strings.EqualFold(s, "Sept") {
		return 9, true
	}
	return 0, false
}

func (p *ValueParser) year(s string) (int, bool) {
	y, ok := digits(s, 1, 4)
	switch {
	case !ok || len(s) == 3:
		return 0, false
	case len(s) == 4:
		return y, y >= 1900
	}
	pivot := p.TwoDigitYearPivot
	if pivot <= 0 {
		pivot = 50
	}
	if y < pivot {
		return 2000 + y, true
	}
	return 1900 + y, true
}

func (p *ValueParser) made(year, month, day int, format string) (Value, bool) {
	if year < 1900 || year > 9999 || month < 1 || month > 12 || day < 1 || day > 31 {
		return Value{}, false
	}
	n, ok := p.DateSystem.Serial(year, time.Month(month), day)
	if !ok {
		return Value{}, false
	}
	// A serial beyond the month's end would name a day of the next month.
	if y, m, d, ok := p.DateSystem.Date(n); !ok || y != year || int(m) != month || d != day {
		return Value{}, false
	}
	return Value{Kind: DateValue, Number: float64(n), Format: format}, true
}

// date reads the forms of a date: numbers separated by the locale's separator,
// "-" or "/", and forms that name the month.
func (p *ValueParser) date(t string, l *numfmt.Locale) (Value, bool) {
	if t[0] >= '0' && t[0] <= '9' {
		if v, ok := p.numericDate(t, l); ok {
			return v, true
		}
	}
	short := "d-mmm"
	f := strings.FieldsFunc(t, func(r rune) bool { return r == ' ' || r == '-' })
	if len(f) < 2 || len(f) > 3 {
		return Value{}, false
	}
	if month, ok := monthName(strings.TrimSuffix(f[0], "."), l); ok {
		// "Jan 2, 2020", "Jan 2020", "Jan 2".
		if len(f) == 3 {
			day, ok1 := strings.CutSuffix(f[1], ",")
			d, ok2 := digits(day, 1, 2)
			y, ok3 := p.year(f[2])
			if !ok1 || !ok2 || !ok3 || t != f[0]+" "+f[1]+" "+f[2] {
				return Value{}, false
			}
			return p.made(y, month, d, "d-mmm-yy")
		}
		if len(t) != len(f[0])+len(f[1])+1 {
			return Value{}, false
		}
		if len(f[1]) == 4 {
			y, ok := p.year(f[1])
			if !ok {
				return Value{}, false
			}
			return p.made(y, month, 1, "mmm-yy")
		}
		if d, ok := digits(f[1], 1, 2); ok && p.DefaultYear != 0 {
			return p.made(p.DefaultYear, month, d, short)
		}
		return Value{}, false
	}
	// "2-Jan-2020", "2 Jan 20", "2-Jan".
	d, ok := digits(f[0], 1, 2)
	month, named := monthName(f[1], l)
	if !ok || !named {
		return Value{}, false
	}
	sep := t[len(f[0])]
	if len(f) == 2 {
		if len(t) != len(f[0])+len(f[1])+1 || p.DefaultYear == 0 {
			return Value{}, false
		}
		return p.made(p.DefaultYear, month, d, short)
	}
	y, ok := p.year(f[2])
	if !ok || t != f[0]+string(sep)+f[1]+string(sep)+f[2] {
		return Value{}, false
	}
	return p.made(y, month, d, "d-mmm-yy")
}

func (p *ValueParser) numericDate(t string, l *numfmt.Locale) (Value, bool) {
	// The order and separator of the locale's short date.
	var order []byte
	own := byte('/')
	for i := range len(l.ShortDate) {
		switch c := l.ShortDate[i] | 0x20; {
		case c == 'd' || c == 'm' || c == 'y':
			if len(order) == 0 || order[len(order)-1] != c {
				order = append(order, c)
			}
		case len(order) == 1 && (l.ShortDate[i] == '.' || l.ShortDate[i] == '-' || l.ShortDate[i] == '/'):
			own = l.ShortDate[i]
		}
	}
	i := 0
	for i < len(t) && t[i] >= '0' && t[i] <= '9' {
		i++
	}
	if i == len(t) {
		return Value{}, false
	}
	sep := t[i]
	if sep != '/' && sep != '-' && sep != own {
		return Value{}, false
	}
	f := strings.Split(t, string(sep))
	dayFirst := len(order) > 0 && order[0] != 'm'
	monthDay := func(a, b string) (month, day int, ok bool) {
		x, ok1 := digits(a, 1, 2)
		y, ok2 := digits(b, 1, 2)
		if dayFirst && !(len(order) > 1 && order[0] == 'y' && order[1] == 'm') {
			x, y = y, x
		}
		return x, y, ok1 && ok2
	}
	switch {
	case len(f) == 3 && len(f[0]) == 4:
		y, ok1 := p.year(f[0])
		m, ok2 := digits(f[1], 1, 2)
		d, ok3 := digits(f[2], 1, 2)
		if ok1 && ok2 && ok3 {
			return p.made(y, m, d, l.ShortDate)
		}
	case len(f) == 3:
		m, d, ok1 := monthDay(f[0], f[1])
		y, ok2 := p.year(f[2])
		if ok1 && ok2 {
			return p.made(y, m, d, l.ShortDate)
		}
	case len(f) == 2 && p.DefaultYear != 0:
		if m, d, ok := monthDay(f[0], f[1]); ok {
			return p.made(p.DefaultYear, m, d, "d-mmm")
		}
	}
	return Value{}, false
}
