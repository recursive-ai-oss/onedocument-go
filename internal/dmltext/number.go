package dmltext

import (
	"strconv"
	"strings"
)

// number writes n in one of the schemes of ST_TextAutonumberScheme (ECMA-376
// Part 1, 20.1.10.61). It reports false for a scheme it writes in Arabic digits
// for want of its own.
func number(scheme string, n int) (string, bool) {
	kind, frame := scheme, ""
	for _, suffix := range []string{"ParenBoth", "ParenR", "Period", "Plain", "Minus"} {
		if k, ok := strings.CutSuffix(scheme, suffix); ok {
			kind, frame = k, suffix
			break
		}
	}
	digits, ok := "", true
	switch kind {
	case "arabic":
		digits = strconv.Itoa(n)
	case "alphaLc":
		digits = letters(n)
	case "alphaUc":
		digits = strings.ToUpper(letters(n))
	case "romanLc":
		digits = strings.ToLower(roman(n))
	case "romanUc":
		digits = roman(n)
	case "circleNumDb", "circleNumWdWhite":
		digits = circled(n, 0x2460)
	case "circleNumWdBlack":
		digits = circled(n, 0x2776)
	default:
		digits, ok = strconv.Itoa(n), false
	}
	switch frame {
	case "ParenBoth":
		return "(" + digits + ")", ok
	case "ParenR":
		return digits + ")", ok
	case "Period":
		return digits + ".", ok
	}
	return digits, ok && frame != "Minus"
}

// letters is a to z, then aa to zz, and so on.
func letters(n int) string {
	return strings.Repeat(string(rune('a'+(n-1)%26)), min((n-1)/26+1, 30))
}

func roman(n int) string {
	if n >= 4000 {
		return strconv.Itoa(n)
	}
	var b strings.Builder
	for _, r := range [...]struct {
		n int
		s string
	}{{1000, "M"}, {900, "CM"}, {500, "D"}, {400, "CD"}, {100, "C"}, {90, "XC"}, {50, "L"}, {40, "XL"},
		{10, "X"}, {9, "IX"}, {5, "V"}, {4, "IV"}, {1, "I"}} {
		for n >= r.n {
			b.WriteString(r.s)
			n -= r.n
		}
	}
	return b.String()
}

// circled is one of the ten digits in circles that begin at first.
func circled(n int, first rune) string {
	if n > 10 {
		return strconv.Itoa(n)
	}
	return string(first + rune(n-1))
}
