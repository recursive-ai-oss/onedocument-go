// Package wordfield evaluates the parts of a word-processing field
// instruction that do not depend on the document: the comparison of IF and its
// relatives (ECMA-376 Part 1, 17.16.3.3) and the formatting switches \#, \@
// and \* (17.16.4). Formatting follows US English.
package wordfield

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Value is what a field formats.
type Value struct {
	// Text is the value as it prints with no switch.
	Text     string
	Number   float64
	IsNumber bool
	Time     time.Time
	IsTime   bool
}

// Text returns a value that is a piece of text.
func Text(s string) Value { return Value{Text: s} }

// Number returns a value that is a number.
func Number(f float64) Value {
	return Value{Text: strconv.FormatFloat(f, 'f', -1, 64), Number: f, IsNumber: true}
}

// Time returns a value that is a date and perhaps a time of day. Without a
// switch it prints as M/d/yyyy, followed by the time when it is not midnight.
func Time(t time.Time) Value {
	picture := "M/d/yyyy"
	if h, m, s := t.Clock(); h != 0 || m != 0 || s != 0 {
		picture += " h:mm:ss AM/PM"
	}
	return Value{Text: DatePicture(t, picture), Time: t, IsTime: true}
}

// Switches are the formatting switches of a field.
type Switches struct {
	Numeric string // \# picture, "" for none
	Date    string // \@ picture, "" for none
	// General holds the arguments of the \* switches in order.
	General []string
}

// Format applies the switches to a value. A picture that the value does not
// suit, such as a numeric picture for text that is no number, leaves it as it
// is. An empty value stays empty.
func Format(v Value, s Switches) string {
	out := v.Text
	if out == "" {
		return ""
	}
	number, isNumber := v.Number, v.IsNumber
	if !isNumber && !v.IsTime {
		number, isNumber = ParseNumber(v.Text)
	}
	switch {
	case s.Date != "":
		if t, ok := v.Time, v.IsTime; ok {
			out = DatePicture(t, s.Date)
		} else if t, ok := ParseDate(v.Text); ok {
			out = DatePicture(t, s.Date)
		}
	case s.Numeric != "" && isNumber:
		out = NumberPicture(number, s.Numeric)
	}
	for _, g := range s.General {
		if t, ok := numberFormat(number, g); ok {
			if isNumber {
				out = t
			}
			continue
		}
		switch strings.ToLower(g) {
		case "upper":
			out = strings.ToUpper(out)
		case "lower":
			out = strings.ToLower(out)
		case "firstcap":
			out = capitalize(strings.ToLower(out))
		case "caps":
			words := strings.Split(out, " ")
			for i, w := range words {
				words[i] = capitalize(w)
			}
			out = strings.Join(words, " ")
		}
	}
	return out
}

// ParseNumber reads a number as data sources write it: digits with an
// optional sign, decimal point, exponent and thousands separators.
func ParseNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.IndexFunc(s, func(r rune) bool { return !strings.ContainsRune("0123456789+-.,eE", r) }) >= 0 {
		return 0, false
	}
	if strings.Contains(s, ",") {
		whole, _, _ := strings.Cut(strings.TrimLeft(s, "+-"), ".")
		groups := strings.Split(whole, ",")
		for i, g := range groups {
			if i == 0 && (len(g) == 0 || len(g) > 3) || i > 0 && len(g) != 3 {
				return 0, false
			}
		}
		s = strings.ReplaceAll(s, ",", "")
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

// ParseDate reads an ISO 8601 date, with or without a time of day, or a date
// written as month/day/year.
func ParseDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02", "2006-01-02T15:04:05", time.RFC3339, "2006-01-02 15:04:05", "1/2/2006", "1/2/2006 15:04"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func capitalize(s string) string {
	_, n := utf8.DecodeRuneInString(s)
	return strings.ToUpper(s[:n]) + s[n:]
}

// Operators are the comparison operators of IF, NEXTIF and SKIPIF.
var Operators = []string{"<>", "<=", ">=", "=", "<", ">"}

// Compare evaluates left op right. Two numbers compare as numbers, anything
// else as text. As in Word, = and <> tell capitals from small letters and the
// ordering operators do not. With = and <>, ? in right stands for one character
// and * for any run of characters; such a pattern takes either case. It reports
// false for an operator it does not know.
func Compare(left, op, right string) (result, ok bool) {
	order := 0
	a, x := ParseNumber(left)
	b, y := ParseNumber(right)
	switch {
	case x && y:
		if a < b {
			order = -1
		} else if a > b {
			order = 1
		}
	case (op == "=" || op == "<>") && strings.ContainsAny(right, "*?"):
		if !wildcard([]rune(strings.ToLower(right)), []rune(strings.ToLower(left))) {
			order = 1
		}
	case op == "=" || op == "<>":
		order = strings.Compare(left, right)
	default:
		order = strings.Compare(strings.ToLower(left), strings.ToLower(right))
	}
	switch op {
	case "=":
		return order == 0, true
	case "<>":
		return order != 0, true
	case "<":
		return order < 0, true
	case "<=":
		return order <= 0, true
	case ">":
		return order > 0, true
	case ">=":
		return order >= 0, true
	}
	return false, false
}

// wildcard matches s against a pattern of ? and *, in time proportional to the
// product of their lengths.
func wildcard(pattern, s []rune) bool {
	p, i, star, mark := 0, 0, -1, 0
	for i < len(s) {
		switch {
		case p < len(pattern) && pattern[p] == '*':
			star, mark = p, i
			p++
		case p < len(pattern) && (pattern[p] == '?' || pattern[p] == s[i]):
			p++
			i++
		case star >= 0:
			mark++
			p, i = star+1, mark
		default:
			return false
		}
	}
	for p < len(pattern) && pattern[p] == '*' {
		p++
	}
	return p == len(pattern)
}
