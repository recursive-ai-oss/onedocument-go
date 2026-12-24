package docbin

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// xel is one element of a property list being built.
type xel struct {
	attrs []string // names and values in turn
	inner string
}

func (e *xel) attr(name, value string) *xel {
	for i := 0; i < len(e.attrs); i += 2 {
		if e.attrs[i] == name {
			e.attrs[i+1] = value
			return e
		}
	}
	e.attrs = append(e.attrs, name, value)
	return e
}

// xset is a property list: elements by their local name, written in the order
// the schema gives them. A list holds few, so they are looked for one by one.
type xset struct{ items []xnamed }

type xnamed struct {
	name string
	e    *xel
}

func (s *xset) get(name string) *xel {
	for i := range s.items {
		if s.items[i].name == name {
			return s.items[i].e
		}
	}
	return nil
}

func (s *xset) el(name string) *xel {
	if e := s.get(name); e != nil {
		return e
	}
	if s.items == nil {
		s.items = make([]xnamed, 0, 8)
	}
	e := &xel{}
	s.items = append(s.items, xnamed{name, e})
	return e
}

// reset returns the element with nothing in it.
func (s *xset) reset(name string) *xel {
	e := s.el(name)
	*e = xel{}
	return e
}

func (s *xset) val(name, value string) { s.reset(name).attr("val", value) }
func (s *xset) num(name string, v int) { s.val(name, strconv.Itoa(v)) }
func (s *xset) del(name string) {
	s.items = slices.DeleteFunc(s.items, func(x xnamed) bool { return x.name == name })
}
func (s *xset) empty() bool          { return len(s.items) == 0 }
func (s *xset) has(name string) bool { return s.get(name) != nil }
func (s *xset) onOff(name string, on bool) {
	if on {
		s.reset(name)
	} else {
		s.val(name, "0")
	}
}

func (s *xset) clone() xset {
	var out xset
	for _, x := range s.items {
		e := out.el(x.name)
		e.attrs, e.inner = slices.Clone(x.e.attrs), x.e.inner
	}
	return out
}

func (s *xset) write(b *strings.Builder, order []string) {
	if len(s.items) == 0 {
		return
	}
	for _, name := range order {
		if e := s.get(name); e != nil {
			writeElement(b, name, e)
		}
	}
}

// writeElement writes an element of the main namespace with its attributes in
// that namespace too.
func writeElement(b *strings.Builder, name string, e *xel) {
	b.WriteString("<w:")
	b.WriteString(name)
	for i := 0; i < len(e.attrs); i += 2 {
		b.WriteString(" w:")
		b.WriteString(e.attrs[i])
		b.WriteString(`="`)
		escape(b, e.attrs[i+1])
		b.WriteByte('"')
	}
	if e.inner == "" {
		b.WriteString("/>")
		return
	}
	b.WriteByte('>')
	b.WriteString(e.inner)
	b.WriteString("</w:")
	b.WriteString(name)
	b.WriteByte('>')
}

// wrap returns the list inside an element of that name, or nothing for an empty
// list.
func (s *xset) wrap(name string, order []string) string {
	var b strings.Builder
	s.write(&b, order)
	if b.Len() == 0 {
		return ""
	}
	return "<w:" + name + ">" + b.String() + "</w:" + name + ">"
}

// escape writes text for XML. Characters XML does not allow are left out.
func escape(b *strings.Builder, s string) {
	for _, c := range s {
		escapeRune(b, c)
	}
}

func escapeRune(b *strings.Builder, c rune) {
	switch {
	case c == '&':
		b.WriteString("&amp;")
	case c == '<':
		b.WriteString("&lt;")
	case c == '>':
		b.WriteString("&gt;")
	case c == '"':
		b.WriteString("&quot;")
	case c == '\t' || c == '\n' || c == '\r':
		b.WriteString("&#" + strconv.Itoa(int(c)) + ";")
	case c < 0x20 || c == 0xFFFE || c == 0xFFFF:
	default:
		b.WriteRune(c)
	}
}

// escapeUTF16 is [escape] of the text that the code units hold. A surrogate
// without its pair becomes U+FFFD.
func escapeUTF16(b *strings.Builder, u []uint16) {
	for i := 0; i < len(u); i++ {
		c := rune(u[i])
		// Most text is printable ASCII, which is written as it is.
		if c >= 0x20 && c < 0x80 && c != '&' && c != '<' && c != '>' && c != '"' {
			b.WriteByte(byte(c))
			continue
		}
		if utf16.IsSurrogate(c) {
			c = utf8.RuneError
			if i+1 < len(u) {
				if pair := utf16.DecodeRune(rune(u[i]), rune(u[i+1])); pair != utf8.RuneError {
					c, i = pair, i+1
				}
			}
		}
		escapeRune(b, c)
	}
}

func escaped(s string) string {
	var b strings.Builder
	escape(&b, s)
	return b.String()
}

func order(names string) []string { return strings.Fields(names) }

var (
	runOrder = order(`rStyle rFonts b bCs i iCs caps smallCaps strike dstrike outline shadow emboss imprint noProof
		snapToGrid vanish webHidden color spacing w kern position sz szCs highlight u effect bdr shd fitText vertAlign
		rtl cs em lang eastAsianLayout specVanish`)
	paraOrder = order(`pStyle keepNext keepLines pageBreakBefore framePr widowControl numPr suppressLineNumbers pBdr
		shd tabs suppressAutoHyphens kinsoku wordWrap overflowPunct topLinePunct autoSpaceDE autoSpaceDN bidi
		adjustRightInd snapToGrid spacing ind contextualSpacing mirrorIndents suppressOverlap jc textDirection
		textAlignment textboxTightWrap outlineLvl`)
	borderOrder = order(`top left start bottom right end insideH insideV between bar tl2br tr2bl`)
)

// Colors.

// colorRef is a COLORREF (2.9.43): red, green, blue and a byte that is 0xFF
// for the automatic color.
func colorRef(v uint32) string {
	if v>>24 == 0xFF {
		return "auto"
	}
	return hex2(byte(v)) + hex2(byte(v>>8)) + hex2(byte(v>>16))
}

func hex2(b byte) string {
	const digits = "0123456789ABCDEF"
	return string([]byte{digits[b>>4], digits[b&15]})
}

// icoColors are the colors of the Ico index (2.9.119), from 1.
var icoColors = []string{"auto", "000000", "0000FF", "00FFFF", "00FF00", "FF00FF", "FF0000", "FFFF00", "FFFFFF",
	"000080", "008080", "008000", "800080", "800000", "808000", "808080", "C0C0C0"}

func icoColor(i int) string {
	if i > 0 && i < len(icoColors) {
		return icoColors[i]
	}
	return "auto"
}

var highlights = []string{"none", "black", "blue", "cyan", "green", "magenta", "red", "yellow", "white", "darkBlue",
	"darkCyan", "darkGreen", "darkMagenta", "darkRed", "darkYellow", "darkGray", "lightGray"}

// Borders.

var borderTypes = map[int]string{1: "single", 2: "thick", 3: "double", 5: "single", 6: "dotted", 7: "dashed",
	8: "dotDash", 9: "dotDotDash", 10: "triple", 11: "thinThickSmallGap", 12: "thickThinSmallGap",
	13: "thinThickThinSmallGap", 14: "thinThickMediumGap", 15: "thickThinMediumGap", 16: "thinThickThinMediumGap",
	17: "thinThickLargeGap", 18: "thickThinLargeGap", 19: "thinThickThinLargeGap", 20: "wave", 21: "doubleWave",
	22: "dashSmallGap", 23: "dashDotStroked", 24: "threeDEmboss", 25: "threeDEngrave", 26: "outset", 27: "inset"}

type border struct {
	kind, width, space int
	color              string
	shadow, frame      bool
}

func (b border) element() *xel {
	val, ok := borderTypes[b.kind]
	switch {
	case b.kind == 0:
		val = "nil"
	case !ok:
		val = "single" // page borders with pictures have no other stand-in
	}
	e := (&xel{}).attr("val", val)
	if b.kind == 0 {
		return e
	}
	e.attr("sz", strconv.Itoa(b.width)).attr("space", strconv.Itoa(b.space)).attr("color", b.color)
	if b.shadow {
		e.attr("shadow", "1")
	}
	if b.frame {
		e.attr("frame", "1")
	}
	return e
}

// brc reads a Brc (2.9.16). set is false for one that says nothing.
func brc(b []byte) (out border, set bool) {
	if len(b) < 8 || le.Uint32(b[4:]) == 0xFFFFFFFF {
		return border{}, false
	}
	flags := le.Uint16(b[6:])
	return border{color: colorRef(le.Uint32(b)), width: int(b[4]), kind: int(b[5]), space: int(flags & 0x1F),
		shadow: flags&0x20 != 0, frame: flags&0x40 != 0}, true
}

// brc80 reads a Brc80 (2.9.17).
func brc80(b []byte) (out border, set bool) {
	if len(b) < 4 || le.Uint32(b) == 0xFFFFFFFF {
		return border{}, false
	}
	return border{width: int(b[0]), kind: int(b[1]), color: icoColor(int(b[2])), space: int(b[3] & 0x1F),
		shadow: b[3]&0x20 != 0, frame: b[3]&0x40 != 0}, true
}

func (s *xset) border(name string, b border) {
	e := s.reset(name)
	*e = *b.element()
}

// Shading.

var patterns = []string{"clear", "solid", "pct5", "pct10", "pct20", "pct25", "pct30", "pct40", "pct50", "pct60",
	"pct70", "pct75", "pct80", "pct90", "horzStripe", "vertStripe", "reverseDiagStripe", "diagStripe", "horzCross",
	"diagCross", "thinHorzStripe", "thinVertStripe", "thinReverseDiagStripe", "thinDiagStripe", "thinHorzCross",
	"thinDiagCross"}

// finePatterns are the shades from ipat 35 on, in thousandths (2.9.121).
var finePatterns = []int{25, 75, 125, 150, 175, 225, 275, 325, 350, 375, 425, 450, 475, 525, 550, 575, 625, 650,
	675, 725, 775, 825, 850, 875, 925, 950, 975}

func pattern(ipat int) string {
	if ipat < len(patterns) {
		return patterns[ipat]
	}
	if i := ipat - 35; i >= 0 && i < len(finePatterns) {
		// The main namespace names only the nearest of the finer shades.
		names := []string{"pct12", "pct15", "pct35", "pct37", "pct45", "pct55", "pct62", "pct65", "pct85", "pct87", "pct95"}
		best, dist := "pct5", 1000
		for _, n := range names {
			v, _ := strconv.Atoi(n[3:])
			if d := max(finePatterns[i]-10*v, 10*v-finePatterns[i]); d < dist {
				best, dist = n, d
			}
		}
		return best
	}
	return "clear"
}

// shading returns the shd element of a foreground, background and pattern, or
// nil where nothing shows.
func shading(fore, back string, ipat int) *xel {
	if ipat == 0xFFFF || ipat == 0 && back == "auto" {
		return nil
	}
	return (&xel{}).attr("val", pattern(ipat)).attr("color", fore).attr("fill", back)
}

// shd reads a Shd (2.9.248).
func shd(b []byte) *xel {
	if len(b) < 10 {
		return nil
	}
	return shading(colorRef(le.Uint32(b)), colorRef(le.Uint32(b[4:])), int(le.Uint16(b[8:])))
}

// shd80 reads a Shd80 (2.9.249).
func shd80(v int) *xel {
	if v == 0xFFFF {
		return nil
	}
	return shading(icoColor(v&0x1F), icoColor(v>>5&0x1F), v>>10)
}

func (s *xset) shade(e *xel) {
	if e == nil {
		s.del("shd")
		return
	}
	*s.reset("shd") = *e
}

// dateTime turns a DTTM (2.9.65) into the form of XML dates, or nothing.
func dateTime(v uint32) string {
	minute, hour, day := int(v&0x3F), int(v>>6&0x1F), int(v>>11&0x1F)
	month, year := int(v>>16&0x0F), 1900+int(v>>20&0x1FF)
	if minute > 59 || hour > 23 || day < 1 || month < 1 || month > 12 {
		return ""
	}
	two := func(n int) string { return string([]byte{byte('0' + n/10), byte('0' + n%10)}) }
	return strconv.Itoa(year) + "-" + two(month) + "-" + two(day) + "T" + two(hour) + ":" + two(minute) + ":00Z"
}

var numberFormats = order(`decimal upperRoman lowerRoman upperLetter lowerLetter ordinal cardinalText ordinalText hex
	chicago ideographDigital japaneseCounting aiueo iroha decimalFullWidth decimalHalfWidth japaneseLegal
	japaneseDigitalTenThousand decimalEnclosedCircle decimalFullWidth2 aiueoFullWidth irohaFullWidth decimalZero
	bullet ganada chosung decimalEnclosedFullstop decimalEnclosedParen decimalEnclosedCircleChinese
	ideographEnclosedCircle ideographTraditional ideographZodiac ideographZodiacTraditional taiwaneseCounting
	ideographLegalTraditional taiwaneseCountingThousand taiwaneseDigital chineseCounting chineseLegalSimplified
	chineseCountingThousand decimal koreanDigital koreanCounting koreanLegal koreanDigital2 hebrew1 arabicAlpha
	hebrew2 arabicAbjad hindiVowels hindiConsonants hindiNumbers hindiCounting thaiLetters thaiNumbers thaiCounting
	vietnameseCounting numberInDash russianLower russianUpper`)

// numberFormat names an nfc ([MS-OSHARED] 2.2.1.3).
func numberFormat(n int) string {
	switch {
	case n == 0xFF:
		return "none"
	case n >= 0 && n < len(numberFormats):
		return numberFormats[n]
	}
	return "decimal"
}
