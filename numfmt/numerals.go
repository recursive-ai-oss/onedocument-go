package numfmt

// Digit sets for [DBNum1] to [DBNum3].
var (
	chinese1  = runes("○一二三四五六七八九")
	japanese1 = runes("〇一二三四五六七八九")
	korean1   = runes("\uff10一二三四五六七八九")
	chinese2  = runes("零壹贰叁肆伍陆柒捌玖")
	taiwan2   = runes("零壹貳參肆伍陸柒捌玖")
	japanese2 = runes("〇壱弐参四伍六七八九")
	korean2   = runes("\uf9b2壹貳\uf96b四伍陸柒捌玖")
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

// dbNumerals returns the digits of [DBNum n] under a locale, and the character
// for ten in place-value numerals. Outside Chinese, Japanese and Korean the
// code changes nothing.
func dbNumerals(n uint8, lcid uint16) (*[10]rune, rune) {
	lang := lcid & 0x3ff
	if lang != 0x04 && lang != 0x11 && lang != 0x12 {
		return nil, 0
	}
	switch {
	case n == 3:
		return fullWidth, 0
	case lang == 0x11 && n == 1:
		return japanese1, '十'
	case lang == 0x11:
		return japanese2, '拾'
	case lang == 0x12 && n == 1:
		return korean1, '十'
	case lang == 0x12:
		return korean2, '拾'
	case n == 1:
		return chinese1, '十'
	case traditionalChinese(lcid):
		return taiwan2, '拾'
	}
	return chinese2, '拾'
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
