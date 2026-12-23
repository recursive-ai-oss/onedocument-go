package numfmt

import "unicode/utf8"

// Digit sets for [DBNum1] to [DBNum3].
var (
	chinese1  = runes("○一二三四五六七八九")
	japanese1 = runes("〇一二三四五六七八九")
	korean1   = runes("\uff10一二三四五\uf9d1七八九")
	chinese2  = runes("零壹贰叁肆伍陆柒捌玖")
	taiwan2   = runes("零壹貳參肆伍陸柒捌玖")
	japanese2 = runes("〇壱弐参四伍六七八九")
	korean2   = runes("\uf9b2壹貳\uf96b四伍\uf9d1七八九")
	fullWidth = runes("０１２３４５６７８９")
)

func runes(s string) *[10]rune {
	var r [10]rune
	i := 0
	for _, c := range s {
		r[i] = c
		i++
	}
	return &r
}

// numerals is how one [DBNum n] code writes numbers under one locale.
type numerals struct {
	digits *[10]rune
	// The rest says how General spells a number out: the characters for ten,
	// a hundred and a thousand, and for the groups of four digits above them.
	small, big [3]rune
	// ten is the character for ten in the fields of a date, or zero where
	// they are written digit by digit.
	ten rune
	// zeros writes one zero for a gap inside a number.
	zeros bool
	// dropOne leaves out a one before ten, a hundred and a thousand.
	dropOne bool
	// bareTen leaves out the one of ten to nineteen in the fields of a date.
	bareTen bool
}

var (
	smallPlain    = [3]rune{'十', '百', '千'}
	smallChinese  = [3]rune{'拾', '佰', '仟'}
	smallJapanese = [3]rune{'拾', '百', '阡'}
	smallKorean   = [3]rune{'\uf973', '百', '阡'}
	bigSimplified = [3]rune{'万', '亿', '兆'}
	bigTradition  = [3]rune{'萬', '億', '兆'}
	bigPlain      = [3]rune{'万', '億', '兆'}
)

// dbNumerals returns how [DBNum n] writes numbers under a locale, or nil where
// the code changes nothing: outside Chinese, Japanese and Korean, and for
// [DBNum4].
func dbNumerals(n uint8, lcid uint16) *numerals {
	lang := lcid & 0x3ff
	if lang != 0x04 && lang != 0x11 && lang != 0x12 || n > 3 {
		return nil
	}
	x := numerals{small: smallPlain, big: bigPlain}
	switch lang {
	case 0x11:
		x.digits, x.dropOne = japanese1, n != 2
		if n == 2 {
			x.digits, x.small, x.big = japanese2, smallJapanese, bigTradition
		}
	case 0x12:
		x.digits, x.dropOne = korean1, n == 3
		if n == 2 {
			x.digits, x.small, x.big = korean2, smallKorean, bigTradition
		}
	default:
		x.digits, x.zeros, x.big = chinese1, true, bigSimplified
		if traditionalChinese(lcid) {
			x.big = bigTradition
		}
		if n == 2 {
			x.digits, x.small = chinese2, smallChinese
			if traditionalChinese(lcid) {
				x.digits = taiwan2
			}
		}
	}
	switch n {
	case 1:
		x.ten, x.bareTen = x.small[0], true
	case 2:
		x.ten = '拾'
		if lang == 0x12 {
			x.ten = x.small[0]
		}
	case 3:
		x.digits = fullWidth
	}
	return &x
}

// spell writes the number d in the place-value form General has under
// [DBNum1] to [DBNum3]: digits with ten, a hundred and a thousand in groups of
// four. A count of the highest group that needs more than four digits is
// written digit by digit. No number takes the scientific form.
func (w *writer) spell(d *decimal) {
	x := w.places
	whole := max(d.p, 0)
	if whole == 0 {
		w.digit(0)
	}
	written := false
	// group writes the digits from i to the end of a group of four.
	group := func(i, end int) {
		gap := false
		for ; i < end; i++ {
			digit, place := d.at(i), end-1-i
			if digit == 0 {
				gap = true
				continue
			}
			if gap && x.zeros && written {
				w.digit(0)
			}
			if !(digit == 1 && place > 0 && x.dropOne) {
				w.digit(digit)
			}
			if place > 0 {
				w.dst = utf8.AppendRune(w.dst, x.small[place-1])
			}
			gap, written = false, true
		}
	}
	i := 0
	for g := 3; g >= 0; g-- {
		end := whole - 4*g
		if end <= i {
			continue
		}
		before := len(w.dst)
		if end-i > 4 {
			for ; i < end; i++ {
				w.digit(d.at(i))
			}
			written = true
		} else {
			group(i, end)
			i = end
		}
		if g > 0 && len(w.dst) > before {
			w.dst = utf8.AppendRune(w.dst, x.big[g-1])
		}
	}
	if d.n > d.p {
		w.dst = append(w.dst, w.sep.Decimal...)
		for i := d.p; i < d.n; i++ {
			w.digit(d.at(i))
		}
	}
}

func traditionalChinese(lcid uint16) bool {
	return lcid == 0x404 || lcid == 0xc04 || lcid == 0x1404 || lcid == 0x7c04
}

// nativeZeros maps the numeral-system byte of a locale tag to the zero of a
// block of ten digits.
var nativeZeros = map[uint8]rune{
	0x02: 0x0660, // Arabic-Indic
	0x03: 0x06f0, // extended Arabic-Indic
	0x04: 0x0966, // Devanagari
	0x05: 0x09e6, // Bengali
	0x06: 0x0a66, // Gurmukhi
	0x07: 0x0ae6, // Gujarati
	0x08: 0x0b66, // Oriya
	0x09: 0x0be6, // Tamil
	0x0a: 0x0c66, // Telugu
	0x0b: 0x0ce6, // Kannada
	0x0c: 0x0d66, // Malayalam
	0x0d: 0x0e50, // Thai
	0x0e: 0x0ed0, // Lao
	0x0f: 0x0f20, // Tibetan
	0x10: 0x1040, // Myanmar
	0x12: 0x17e0, // Khmer
	0x13: 0x1810, // Mongolian
}

var nativeSets = func() map[uint8]*[10]rune {
	m := make(map[uint8]*[10]rune, len(nativeZeros))
	for id, zero := range nativeZeros {
		var r [10]rune
		for i := range r {
			r[i] = zero + rune(i)
		}
		m[id] = &r
	}
	return m
}()

func nativeNumerals(id uint8) *[10]rune { return nativeSets[id] }
