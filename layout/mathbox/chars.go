package mathbox

import (
	"strings"
	"unicode"
)

// The atom classes of TeX (The TeXbook, chapter 17).
type class uint8

const (
	classOrd class = iota
	classOp
	classBin
	classRel
	classOpen
	classClose
	classPunct
	classInner
)

// spacing is the space between two atoms (The TeXbook, chapter 18): 1 thin, 2
// medium, 3 thick; a negative one is left out in scripts.
var spacing = [8][8]int8{
	{0, 1, -2, -3, 0, 0, 0, -1},
	{1, 1, 0, -3, 0, 0, 0, -1},
	{-2, -2, 0, 0, -2, 0, 0, -2},
	{-3, -3, 0, 0, -3, 0, 0, -3},
	{0, 0, 0, 0, 0, 0, 0, 0},
	{0, 1, -2, -3, 0, 0, 0, -1},
	{-1, -1, 0, -1, -1, -1, -1, -1},
	{-1, 1, -2, -3, -1, 0, -1, -1},
}

// mu are the widths of the three spaces in eighteenths of an em.
var mu = [4]int64{0, 3, 4, 5}

func classOf(r rune) class {
	switch {
	case strings.ContainsRune("+−±∓×÷∗⋅∘∙•⊕⊖⊗⊘⊙∩∪∧∨∖⋆†‡⊓⊔⊎", r):
		return classBin
	case strings.ContainsRune("=<>:∈∉∋∝∣∥⊢⊣⊤⊥⊧⊨", r), r >= 0x2190 && r <= 0x21FF, r >= 0x223C && r <= 0x228B,
		r >= 0x228F && r <= 0x2292, r >= 0x27F5 && r <= 0x27FF:
		return classRel
	case strings.ContainsRune("([{⟨⌊⌈", r):
		return classOpen
	case strings.ContainsRune(")]}⟩⌋⌉", r):
		return classClose
	case r == ',' || r == ';':
		return classPunct
	}
	return classOrd
}

// The letters that Unicode had before the Mathematical Alphanumeric Symbols
// block, which leaves their places empty.
var letterlike = map[rune]rune{
	0x1D455: 0x210E, 0x1D49D: 0x212C, 0x1D4A0: 0x2130, 0x1D4A1: 0x2131, 0x1D4A3: 0x210B, 0x1D4A4: 0x2110,
	0x1D4A7: 0x2112, 0x1D4A8: 0x2133, 0x1D4AD: 0x211B, 0x1D4BA: 0x212F, 0x1D4BC: 0x210A, 0x1D4C4: 0x2134,
	0x1D506: 0x212D, 0x1D50B: 0x210C, 0x1D50C: 0x2111, 0x1D515: 0x211C, 0x1D51D: 0x2128, 0x1D53A: 0x2102,
	0x1D53F: 0x210D, 0x1D545: 0x2115, 0x1D547: 0x2119, 0x1D548: 0x211A, 0x1D549: 0x211D, 0x1D551: 0x2124,
}

// alphabets are the first code points of the styles: Latin capitals (the small
// letters follow 26 on), Greek capitals (the small ones 26 on) and digits; 0
// where Unicode has none. They are indexed by script, then bold plus twice
// italic.
var alphabets = map[string][4]struct{ latin, greek, digit rune }{
	"roman":         {{0, 0, 0}, {0x1D400, 0x1D6A8, 0x1D7CE}, {0x1D434, 0x1D6E2, 0}, {0x1D468, 0x1D71C, 0x1D7CE}},
	"script":        {{0x1D49C, 0, 0}, {0x1D4D0, 0, 0x1D7CE}, {0x1D49C, 0, 0}, {0x1D4D0, 0, 0x1D7CE}},
	"fraktur":       {{0x1D504, 0, 0}, {0x1D56C, 0, 0x1D7CE}, {0x1D504, 0, 0}, {0x1D56C, 0, 0x1D7CE}},
	"double-struck": {{0x1D538, 0, 0x1D7D8}, {0x1D538, 0, 0x1D7D8}, {0x1D538, 0, 0x1D7D8}, {0x1D538, 0, 0x1D7D8}},
	"sans-serif":    {{0x1D5A0, 0, 0x1D7E2}, {0x1D5D4, 0x1D756, 0x1D7EC}, {0x1D608, 0, 0x1D7E2}, {0x1D63C, 0x1D790, 0x1D7EC}},
	"monospace":     {{0x1D670, 0, 0x1D7F6}, {0x1D670, 0, 0x1D7F6}, {0x1D670, 0, 0x1D7F6}, {0x1D670, 0, 0x1D7F6}},
}

// mathRune is the character that shows r in the given script and style
// (ECMA-376 Part 1, 22.1.2.94 and 111). With no style stated, Latin and small
// Greek letters are italic and the rest upright.
func mathRune(r rune, script, style string, stated bool) rune {
	switch r {
	case '-':
		return '−'
	case '\'':
		return '′'
	}
	bold := style == "b" || style == "bi"
	italic := style == "i" || style == "bi"
	if !stated && unicode.IsUpper(r) && r > 0x7F {
		italic = false
	}
	i := 0
	if bold {
		i++
	}
	if italic {
		i += 2
	}
	a := alphabets[script][i]
	var out rune
	switch {
	case r >= 'A' && r <= 'Z' && a.latin != 0:
		out = a.latin + r - 'A'
	case r >= 'a' && r <= 'z' && a.latin != 0:
		out = a.latin + 26 + r - 'a'
	case r >= 0x0391 && r <= 0x03A9 && r != 0x03A2 && a.greek != 0:
		out = a.greek + r - 0x0391
	case r >= 0x03B1 && r <= 0x03C9 && a.greek != 0:
		out = a.greek + 26 + r - 0x03B1
	case r >= '0' && r <= '9' && a.digit != 0:
		out = a.digit + r - '0'
	default:
		return r
	}
	if other, ok := letterlike[out]; ok {
		return other
	}
	return out
}

// combining is the combining form of an accent written as a spacing character.
func combining(r rune) rune {
	switch r {
	case '^', 'ˆ':
		return 0x0302
	case '~', '˜':
		return 0x0303
	case '¯', '‾':
		return 0x0305
	case '˙', '.':
		return 0x0307
	case '¨':
		return 0x0308
	case '→':
		return 0x20D7
	}
	return r
}
