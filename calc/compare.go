package calc

import (
	"math"
	"strconv"
	"unicode"
	"unicode/utf8"
)

// Compare orders two scalar values as Excel's comparison operators do and
// returns -1, 0 or +1. Numbers come before text and text before logical
// values; no conversion takes place between them. A blank takes the empty
// value of the other side's type (0, "" or FALSE). Numbers that agree to 15
// significant digits are equal, and text is compared without regard to case.
// Error values must be handled by the caller; here they sort last by code.
func Compare(a, b Value) int {
	if a.kind == KindBlank {
		a = blankAs(b.kind)
	}
	if b.kind == KindBlank {
		b = blankAs(a.kind)
	}
	if a.kind != b.kind {
		if rank(a.kind) < rank(b.kind) {
			return -1
		}
		return 1
	}
	switch a.kind {
	case KindNumber, KindBool:
		return compareNumbers(a.num, b.num)
	case KindText:
		return compareText(a.str, b.str)
	case KindError:
		return int(a.code) - int(b.code)
	}
	return 0
}

func blankAs(k Kind) Value {
	switch k {
	case KindText:
		return Value{kind: KindText}
	case KindBool:
		return Value{kind: KindBool}
	}
	return Value{kind: KindNumber}
}

func rank(k Kind) int {
	switch k {
	case KindNumber:
		return 0
	case KindText:
		return 1
	case KindBool:
		return 2
	}
	return 3
}

func compareNumbers(a, b float64) int {
	if a == b || equal15(a, b) {
		return 0
	}
	if a < b {
		return -1
	}
	return 1
}

// equal15 reports whether two numbers agree when written with 15 significant
// digits.
func equal15(a, b float64) bool {
	if a == b {
		return true
	}
	if math.Abs(a-b) > math.Abs(a)*1e-13 || (a < 0) != (b < 0) {
		return false
	}
	var x, y [32]byte
	return string(strconv.AppendFloat(x[:0], a, 'e', 14, 64)) == string(strconv.AppendFloat(y[:0], b, 'e', 14, 64))
}

// compareText is a case-insensitive word sort. Hyphens and apostrophes are
// skipped, and accents ignored, unless the texts are otherwise equal;
// punctuation sorts before digits and digits before letters.
func compareText(a, b string) int {
	x, y := sortReader{s: a}, sortReader{s: b}
	accents := 0
	for {
		r, i, more1 := x.next()
		s, j, more2 := y.next()
		if !more1 || !more2 {
			if more1 {
				return 1
			}
			if more2 {
				return -1
			}
			break
		}
		if ka, kb := sortKey(r), sortKey(s); ka != kb {
			if ka < kb {
				return -1
			}
			return 1
		}
		if accents == 0 {
			accents = i - j
		}
	}
	if accents != 0 {
		return max(-1, min(accents, 1))
	}
	// Only the skipped characters can differ now: the text that has one first
	// sorts last.
	for i := 0; i < len(a) || i < len(b); i++ {
		p, q := i < len(a) && skipped(a[i]), i < len(b) && skipped(b[i])
		if p != q {
			if p {
				return 1
			}
			return -1
		}
	}
	return 0
}

func skipped(c byte) bool { return c == '-' || c == '\'' }

// accented lists, for each base letter, its accented forms.
var accented = map[rune]string{
	'a': "àáâãäåāăą", 'c': "çćĉċč", 'd': "ď", 'e': "èéêëēĕėęě", 'g': "ĝğġģ",
	'i': "ìíîïĩīĭį", 'l': "ĺļľ", 'n': "ñńņň", 'o': "òóôõöōŏő", 'r': "ŕŗř",
	's': "śŝşš", 't': "ţť", 'u': "ùúûüũūŭůűų", 'y': "ýÿŷ", 'z': "źżž",
}

var baseLetter = func() map[rune]rune {
	m := map[rune]rune{}
	for base, forms := range accented {
		for _, r := range forms {
			m[r] = base
		}
	}
	return m
}()

// sortReader yields the letters of a text as they take part in ordering.
type sortReader struct {
	s    string
	rest rune // the second letter of a ligature
}

// next returns the next base letter and a weight for its accent.
func (t *sortReader) next() (r rune, accent int, ok bool) {
	if r = t.rest; r != 0 {
		t.rest = 0
		return r, 0, true
	}
	for t.s != "" {
		r, n := utf8.DecodeRuneInString(t.s)
		t.s = t.s[n:]
		if r < 0x80 {
			if skipped(byte(r)) {
				continue
			}
			return r, 0, true
		}
		switch r = unicode.ToLower(r); r {
		case 'ß':
			t.rest = 's'
			return 's', 0, true
		case 'æ':
			t.rest = 'e'
			return 'a', 0, true
		case 'œ':
			t.rest = 'e'
			return 'o', 0, true
		}
		if base, found := baseLetter[r]; found {
			return base, int(r), true
		}
		return r, 0, true
	}
	return 0, 0, false
}

func sortKey(r rune) uint64 {
	class := uint64(0)
	switch {
	case unicode.IsDigit(r):
		class = 1
	case unicode.IsLetter(r):
		class = 2
		r = unicode.ToLower(unicode.ToUpper(r))
	}
	return class<<32 | uint64(r)
}

// snap is Excel's treatment of a sum or difference that is almost zero: a
// result smaller than 8 units in the last place of the larger operand is 0.
func snap(a, b, r float64) float64 {
	if r == 0 {
		return 0
	}
	m := math.Abs(a)
	if n := math.Abs(b); n > m {
		m = n
	}
	// The bound below is never above this one, and most sums pass it, which
	// spares taking m apart.
	if math.Abs(r) >= m*0x1p-49 {
		return r
	}
	if m == 0 || math.IsInf(m, 0) {
		return r
	}
	_, e := math.Frexp(m) // m is in [2^(e-1), 2^e)
	if math.Abs(r) < math.Ldexp(1, e-1-49) {
		return 0
	}
	return r
}

// addSnapped adds two numbers the way SUM accumulates: a result that is
// almost zero compared with its terms is exactly zero.
func addSnapped(a, b float64) float64 { return snap(a, b, a+b) }
