package odf

import (
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ParseLength returns a length of OpenDocument (Part 3, 18.3.18) in points:
// a number with one of the units cm, mm, in, pt, pc and px, a pixel being 1/96
// inch.
func ParseLength(s string) (points float64, ok bool) {
	s = strings.TrimSpace(s)
	if len(s) < 3 {
		return 0, false
	}
	var perInch float64
	switch s[len(s)-2:] {
	case "cm":
		perInch = 2.54
	case "mm":
		perInch = 25.4
	case "in":
		perInch = 1
	case "pt":
		perInch = 72
	case "pc":
		perInch = 6
	case "px":
		perInch = 96
	default:
		return 0, false
	}
	num := s[:len(s)-2]
	for i := 0; i < len(num); i++ {
		if c := num[i]; (c < '0' || c > '9') && c != '.' && (c != '-' || i != 0) {
			return 0, false
		}
	}
	v, err := strconv.ParseFloat(num, 64)
	if err != nil || math.Abs(v) > 1e9 {
		return 0, false
	}
	return v * 72 / perInch, true
}

// EncodeName turns the display name of a style into a style:name the way
// LibreOffice does: a character that may not stand in an XML name, and the
// underscore, is written _hex_.
func EncodeName(display string) string {
	var b strings.Builder
	for i, r := range display {
		if unicode.IsLetter(r) || i > 0 && (unicode.IsDigit(r) || r == '-' || r == '.') {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('_')
		b.WriteString(strconv.FormatInt(int64(r), 16))
		b.WriteByte('_')
	}
	return b.String()
}

// DecodeName undoes [EncodeName]. An underscore that does not start _hex_
// stands for itself.
func DecodeName(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); {
		if name[i] == '_' {
			if end := strings.IndexByte(name[i+1:], '_'); end > 0 && end <= 6 {
				n, err := strconv.ParseUint(name[i+1:i+1+end], 16, 32)
				if err == nil && n <= unicode.MaxRune && utf8.ValidRune(rune(n)) {
					b.WriteRune(rune(n))
					i += end + 2
					continue
				}
			}
		}
		b.WriteByte(name[i])
		i++
	}
	return b.String()
}
