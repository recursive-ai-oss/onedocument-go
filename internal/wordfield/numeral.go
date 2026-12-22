package wordfield

import (
	"math"
	"strconv"
	"strings"
)

// numberFormat writes a number as a general switch of ECMA-376 Part 1,
// 17.16.4.3.1 says, and reports whether the switch is one of those for numbers.
// A number the form cannot write, such as zero in Roman numerals, prints in
// digits.
func numberFormat(v float64, name string) (string, bool) {
	lower := strings.ToLower(name)
	switch lower {
	case "arabic", "arabicdash", "roman", "alphabetic", "ordinal", "cardtext", "ordtext", "hex", "dollartext":
	default:
		return "", false
	}
	plain := strconv.FormatFloat(v, 'f', -1, 64)
	if math.IsNaN(v) || math.Abs(v) >= 1e15 {
		return plain, true
	}
	n := int64(math.Round(math.Abs(v)))
	minus := ""
	if v < 0 && n != 0 {
		minus = "-"
	}
	// The case of the switch is the case of the letters written.
	cased := func(s string) string {
		if name[0] >= 'A' && name[0] <= 'Z' {
			return strings.ToUpper(s)
		}
		return strings.ToLower(s)
	}
	switch lower {
	case "arabic":
		return minus + strconv.FormatInt(n, 10), true
	case "arabicdash":
		return "- " + minus + strconv.FormatInt(n, 10) + " -", true
	case "roman":
		if n < 1 || n > 32767 || minus != "" {
			return plain, true
		}
		var b strings.Builder
		for _, r := range []struct {
			v int64
			s string
		}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"}, {10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}} {
			for n >= r.v {
				b.WriteString(r.s)
				n -= r.v
			}
		}
		return cased(b.String()), true
	case "alphabetic":
		if n < 1 || n > 780 || minus != "" {
			return plain, true
		}
		return cased(strings.Repeat(string(rune('a'+(n-1)%26)), int((n-1)/26)+1)), true
	case "ordinal":
		suffix := "th"
		if n%100 < 11 || n%100 > 13 {
			switch n % 10 {
			case 1:
				suffix = "st"
			case 2:
				suffix = "nd"
			case 3:
				suffix = "rd"
			}
		}
		return minus + strconv.FormatInt(n, 10) + suffix, true
	case "hex":
		return minus + strings.ToUpper(strconv.FormatInt(n, 16)), true
	case "cardtext":
		return minus + cardinal(n), true
	case "ordtext":
		return minus + ordinal(n), true
	}
	cents := int64(math.Round(math.Abs(v) * 100))
	tail := strconv.FormatInt(cents%100, 10)
	if len(tail) < 2 {
		tail = "0" + tail
	}
	if v >= 0 || cents == 0 {
		minus = ""
	}
	return minus + cardinal(cents/100) + " and " + tail + "/100", true
}

var (
	ones = strings.Fields("zero one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen seventeen eighteen nineteen")
	tens = strings.Fields("zero ten twenty thirty forty fifty sixty seventy eighty ninety")
)

// cardinal writes a number of at most fifteen digits in English words.
func cardinal(n int64) string {
	if n < 20 {
		return ones[n]
	}
	if n < 100 {
		if n%10 == 0 {
			return tens[n/10]
		}
		return tens[n/10] + "-" + ones[n%10]
	}
	for _, s := range []struct {
		v    int64
		name string
	}{{1e12, "trillion"}, {1e9, "billion"}, {1e6, "million"}, {1e3, "thousand"}, {100, "hundred"}} {
		if n >= s.v {
			out := cardinal(n/s.v) + " " + s.name
			if r := n % s.v; r != 0 {
				out += " " + cardinal(r)
			}
			return out
		}
	}
	return ""
}

var ordinals = map[string]string{"one": "first", "two": "second", "three": "third", "five": "fifth",
	"eight": "eighth", "nine": "ninth", "twelve": "twelfth"}

func ordinal(n int64) string {
	s := cardinal(n)
	i := strings.LastIndexAny(s, " -") + 1
	last := s[i:]
	switch w, ok := ordinals[last]; {
	case ok:
		last = w
	case strings.HasSuffix(last, "y"):
		last = strings.TrimSuffix(last, "y") + "ieth"
	default:
		last += "th"
	}
	return s[:i] + last
}
