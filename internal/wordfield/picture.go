package wordfield

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// maxPicture bounds the length of a picture, and so the length of what it
// prints.
const maxPicture = 512

// DatePicture writes t as a date and time picture says (ECMA-376 Part 1,
// 17.16.4.1): M, d, y, h, H, m and s in their counts, am/pm and a/p, text in
// apostrophes and characters after a backslash as they are.
func DatePicture(t time.Time, picture string) string {
	if len(picture) > maxPicture {
		return picture[:0]
	}
	var b strings.Builder
	for i := 0; i < len(picture); {
		rest := picture[i:]
		if rest[0] == '\'' {
			end := strings.IndexByte(rest[1:], '\'')
			if end < 0 {
				b.WriteString(rest[1:])
				break
			}
			b.WriteString(rest[1 : 1+end])
			i += end + 2
			continue
		}
		if rest[0] == '\\' && len(rest) > 1 {
			b.WriteByte(rest[1])
			i += 2
			continue
		}
		if len(rest) >= 5 && strings.EqualFold(rest[:5], "am/pm") {
			b.WriteString(t.Format("PM"))
			i += 5
			continue
		}
		if len(rest) >= 3 && strings.EqualFold(rest[:3], "a/p") {
			s := t.Format("PM")[:1]
			if rest[0] == 'a' {
				s = strings.ToLower(s)
			}
			b.WriteString(s)
			i += 3
			continue
		}
		c := rest[0]
		n := 1
		for n < len(rest) && rest[n] == c {
			n++
		}
		number := func(v int) {
			if n > 1 && v < 10 {
				b.WriteByte('0')
			}
			b.WriteString(strconv.Itoa(v))
		}
		switch c {
		case 'M':
			switch {
			case n >= 4:
				b.WriteString(t.Month().String())
			case n == 3:
				b.WriteString(t.Month().String()[:3])
			default:
				number(int(t.Month()))
			}
		case 'd':
			switch {
			case n >= 4:
				b.WriteString(t.Weekday().String())
			case n == 3:
				b.WriteString(t.Weekday().String()[:3])
			default:
				number(t.Day())
			}
		case 'y', 'Y':
			if n <= 2 {
				b.WriteString(t.Format("06"))
			} else {
				b.WriteString(t.Format("2006"))
			}
		case 'h':
			number((t.Hour()+11)%12 + 1)
		case 'H':
			number(t.Hour())
		case 'm':
			number(t.Minute())
		case 's', 'S':
			number(t.Second())
		default:
			b.WriteString(rest[:n])
		}
		i += n
	}
	return b.String()
}

// numberSections splits a picture at the semicolons outside quoted text.
func numberSections(picture string) []string {
	var out []string
	start, quoted := 0, false
	for i := 0; i < len(picture); i++ {
		switch picture[i] {
		case '\'':
			quoted = !quoted
		case ';':
			if !quoted {
				out = append(out, picture[start:i])
				start = i + 1
			}
		}
	}
	return append(out, picture[start:])
}

type pictureToken struct {
	digit byte   // '0', '#' or 'x' for a placeholder
	sign  byte   // '-' or '+'
	text  string // literal text
}

// NumberPicture writes v as a numeric picture says (ECMA-376 Part 1,
// 17.16.4.2). Up to three sections, for positive numbers, negative numbers and
// zero, are separated by semicolons. 0 is a digit that is always shown, # one
// that is a space where the number has none, and x drops the digits to its
// left or rounds at its place. A minus sign stands for itself or a space, a
// plus sign for the sign of the number. Text in apostrophes and any other
// character are written as they are.
func NumberPicture(v float64, picture string) string {
	if len(picture) > maxPicture || math.IsNaN(v) || math.IsInf(v, 0) {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	sections := numberSections(picture)
	negative := v < 0
	abs := math.Abs(v)
	chosen, sign := 0, negative
	switch {
	case negative && len(sections) > 1:
		chosen, sign = 1, false
	case v == 0 && len(sections) > 2:
		chosen = 2
	}
	section := sections[chosen]

	var whole, decimals []pictureToken
	point, grouping, hasSign, drop := false, false, false, false
	for i := 0; i < len(section); {
		var t pictureToken
		switch c := section[i]; c {
		case '0', '#', 'x', 'X':
			t.digit = c | 0x20
			if c == '0' || c == '#' {
				t.digit = c
			}
			drop = drop || t.digit == 'x'
			i++
		case '-', '+':
			t.sign, hasSign = c, true
			i++
		case '.':
			i++
			if !point {
				point = true
				continue
			}
			t.text = "."
		case ',':
			i++
			if !point && len(whole) > 0 {
				grouping = true
				continue
			}
			t.text = ","
		case '\'':
			end := strings.IndexByte(section[i+1:], '\'')
			if end < 0 {
				end = len(section) - i - 1
			}
			t.text = section[i+1 : i+1+end]
			i += end + 2
		default:
			_, n := utf8.DecodeRuneInString(section[i:])
			t.text = section[i : i+n]
			i += n
		}
		if point {
			decimals = append(decimals, t)
		} else {
			whole = append(whole, t)
		}
	}
	places := 0
	for _, t := range decimals {
		if t.digit != 0 {
			places++
		}
	}
	integer, fraction := round(abs, places)
	zero := integer == "" && strings.Trim(fraction, "0") == ""
	if zero {
		sign, negative = false, false
	}

	signText := func(c byte) string {
		switch {
		case chosen > 0:
			return string(c)
		case negative:
			return "-"
		case c == '+' && v > 0:
			return "+"
		}
		return " "
	}

	// The whole part is filled from the right.
	first := slices.IndexFunc(whole, func(t pictureToken) bool { return t.digit != 0 })
	var reversed []string
	digits, written := len(integer), 0
	put := func(c byte) {
		if grouping && written > 0 && written%3 == 0 {
			reversed = append(reversed, ",")
		}
		reversed = append(reversed, string(c))
		written++
	}
	for i := len(whole) - 1; i >= 0; i-- {
		t := whole[i]
		switch {
		case t.sign != 0:
			reversed = append(reversed, signText(t.sign))
		case t.digit == 0:
			reversed = append(reversed, t.text)
		default:
			switch {
			case digits > 0:
				digits--
				put(integer[digits])
			case t.digit == '0':
				put('0')
			case t.digit == '#' && !grouping && !drop:
				reversed = append(reversed, " ")
			}
			// The leftmost placeholder takes the digits that are left.
			if i == first && t.digit != 'x' {
				for digits > 0 {
					digits--
					put(integer[digits])
				}
			}
		}
	}
	if first < 0 {
		// No place for the whole part is stated; it is not lost.
		var lead []string
		for digits > 0 {
			digits--
			lead = append(lead, string(integer[digits]))
		}
		reversed = append(lead, reversed...)
	}
	slices.Reverse(reversed)
	var b strings.Builder
	if sign && !hasSign {
		b.WriteByte('-')
	}
	for _, s := range reversed {
		b.WriteString(s)
	}
	if point {
		b.WriteByte('.')
	}
	at := 0
	for _, t := range decimals {
		switch {
		case t.sign != 0:
			b.WriteString(signText(t.sign))
		case t.digit == 0:
			b.WriteString(t.text)
		default:
			b.WriteByte(fraction[at])
			at++
		}
	}
	return b.String()
}

// round rounds a non-negative number half away from zero to the given decimal
// places, as its shortest decimal form reads. It returns the digits of the
// whole part, none for zero, and those after the point.
func round(v float64, places int) (integer, fraction string) {
	s := strconv.FormatFloat(v, 'f', -1, 64)
	integer, fraction, _ = strings.Cut(s, ".")
	if len(fraction) > places {
		up := fraction[places] >= '5'
		digits := []byte(integer + fraction[:places])
		for i := len(digits) - 1; up && i >= 0; i-- {
			if digits[i] < '9' {
				digits[i]++
				up = false
			} else {
				digits[i] = '0'
			}
		}
		if up {
			digits = append([]byte{'1'}, digits...)
		}
		integer, fraction = string(digits[:len(digits)-places]), string(digits[len(digits)-places:])
	}
	fraction += strings.Repeat("0", places-len(fraction))
	return strings.TrimLeft(integer, "0"), fraction
}
