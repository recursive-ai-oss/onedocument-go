package pptbin

import (
	"slices"
	"strconv"
	"strings"
)

// The numbering schemes of TextAutoNumberSchemeEnum (2.13.29), in order, as
// ST_TextAutonumberScheme names them.
var autoNumberNames = strings.Fields(`alphaLcPeriod alphaUcPeriod arabicParenR arabicPeriod romanLcParenBoth
	romanLcParenR romanLcPeriod romanUcPeriod alphaLcParenBoth alphaLcParenR alphaUcParenBoth alphaUcParenR
	arabicParenBoth arabicPlain romanUcParenBoth romanUcParenR ea1ChsPlain ea1ChsPeriod circleNumDbPlain
	circleNumWdWhitePlain circleNumWdBlackPlain ea1ChtPlain ea1ChtPeriod arabic1Minus arabic2Minus hebrew2Minus
	ea1JpnKorPlain ea1JpnKorPeriod arabicDbPlain arabicDbPeriod thaiAlphaPeriod thaiAlphaParenR thaiAlphaParenBoth
	thaiNumPeriod thaiNumParenR thaiNumParenBoth hindiAlphaPeriod hindiNumPeriod ea1JpnChsDbPeriod hindiNumParenR
	hindiAlpha1Period`)

var alignNames = []string{"l", "ctr", "r", "just", "dist", "thaiDist", "justLow"}
var fontAlignNames = []string{"base", "t", "ctr", "b"}

// emu converts master units, 1/576 of an inch, to EMU.
func emu(v int) int { return v * 3175 / 2 }

func itoa(v int) string { return strconv.Itoa(v) }

func (c *conversion) font(i uint16) string {
	if int(i) < len(c.f.fonts) {
		return c.f.fonts[i]
	}
	return ""
}

// spacing writes a ParaSpacing (2.2.20): a share of the line when positive,
// master units when negative.
func spacing(b *strings.Builder, name string, v int16) {
	b.WriteString("<a:" + name + ">")
	if v >= 0 {
		b.WriteString(`<a:spcPct val="` + itoa(min(int(v), 13200)*1000) + `"/>`)
	} else {
		// 1/576 inch is an eighth of a point.
		b.WriteString(`<a:spcPts val="` + itoa(min((-int(v)*25+1)/2, 158400)) + `"/>`)
	}
	b.WriteString("</a:" + name + ">")
}

// margins are the margin and first line position of a paragraph, both from the
// edge of the text box.
type margins struct{ left, indent int }

// paragraphXML writes the paragraph properties p sets, as the element name.
// m is nil when the margins are to be inherited. number is the automatic
// numbering; defaults is the content of defRPr, for list styles.
func (c *conversion) paragraphXML(b *strings.Builder, name string, p pfProps, level int, m *margins, number autoNumber, defaults string) {
	b.WriteString("<a:" + name)
	if m != nil {
		b.WriteString(` marL="` + itoa(max(min(emu(m.left), 51206400), 0)) + `"`)
	}
	if name == "pPr" {
		b.WriteString(` lvl="` + itoa(level) + `"`)
	}
	if m != nil {
		b.WriteString(` indent="` + itoa(max(min(emu(m.indent-m.left), 51206400), -51206400)) + `"`)
	}
	if p.mask&pfAlign != 0 && int(p.align) < len(alignNames) {
		b.WriteString(` algn="` + alignNames[p.align] + `"`)
	}
	if p.mask&pfDefaultTab != 0 {
		b.WriteString(` defTabSz="` + itoa(emu(int(p.defaultTab))) + `"`)
	}
	if p.mask&pfDirection != 0 {
		b.WriteString(` rtl="` + map[bool]string{false: "0", true: "1"}[p.direction == 1] + `"`)
	}
	if p.mask&pfFontAlign != 0 && int(p.fontAlign) < len(fontAlignNames) {
		b.WriteString(` fontAlgn="` + fontAlignNames[p.fontAlign] + `"`)
	}
	b.WriteByte('>')
	if p.mask&pfLineSpacing != 0 {
		spacing(b, "lnSpc", p.line)
	}
	if p.mask&pfSpaceBefore != 0 {
		spacing(b, "spcBef", p.before)
	}
	if p.mask&pfSpaceAfter != 0 {
		spacing(b, "spcAft", p.after)
	}
	c.bulletXML(b, p, number)
	if p.mask&pfTabStops != 0 && len(p.tabs) > 0 {
		b.WriteString("<a:tabLst>")
		kinds := []string{"l", "ctr", "r", "dec"}
		for _, t := range p.tabs[:min(len(p.tabs), 32)] {
			b.WriteString(`<a:tab pos="` + itoa(emu(int(int16(t.position)))) + `" algn="` + kinds[min(int(t.kind), 3)] + `"/>`)
		}
		b.WriteString("</a:tabLst>")
	}
	b.WriteString(defaults)
	b.WriteString("</a:" + name + ">")
}

// bulletXML writes the bullet (2.9.20, 2.9.22). A flag that is set and false
// makes the bullet follow the text; a value without its flag counts.
func (c *conversion) bulletXML(b *strings.Builder, p pfProps, number autoNumber) {
	off := p.mask&pfHasBullet != 0 && p.bulletFlags&1 == 0
	follows := func(bit uint32) bool { return p.mask&bit != 0 && p.bulletFlags&uint16(bit) == 0 }
	if !off {
		if follows(pfBulletHasColor) {
			b.WriteString("<a:buClrTx/>")
		} else if p.mask&pfBulletColor != 0 {
			if x := textColor(p.bulletColor); x != "" {
				b.WriteString("<a:buClr>" + x + "</a:buClr>")
			}
		}
		if follows(pfBulletHasSize) {
			b.WriteString("<a:buSzTx/>")
		} else if p.mask&pfBulletSize != 0 {
			switch v := int(p.bulletSize); {
			case v >= 25 && v <= 400:
				b.WriteString(`<a:buSzPct val="` + itoa(v*1000) + `"/>`)
			case v <= -1 && v >= -4000:
				b.WriteString(`<a:buSzPts val="` + itoa(max(-v*100, 100)) + `"/>`)
			}
		}
		if follows(pfBulletHasFont) {
			b.WriteString("<a:buFontTx/>")
		} else if p.mask&pfBulletFont != 0 {
			if face := c.font(p.bulletFont); face != "" {
				b.WriteString(`<a:buFont typeface="` + esc(face) + `"/>`)
			}
		}
	}
	switch {
	case off:
		b.WriteString("<a:buNone/>")
	case number.on && number.scheme < len(autoNumberNames):
		b.WriteString(`<a:buAutoNum type="` + autoNumberNames[number.scheme] + `"`)
		if number.start > 1 {
			b.WriteString(` startAt="` + itoa(min(number.start, 32767)) + `"`)
		}
		b.WriteString("/>")
	case p.mask&pfBulletChar != 0 && p.bulletChar != 0:
		b.WriteString(`<a:buChar char="` + esc(string(rune(p.bulletChar))) + `"/>`)
	}
}

// characterXML writes the character properties p sets, as the element name.
// attrs are written before them, latin is the Latin face when p sets none, and
// links are the hyperlink elements.
func (c *conversion) characterXML(b *strings.Builder, name string, p cfProps, attrs, latin, links string) {
	b.WriteString("<a:" + name + attrs)
	if p.mask&cfSize != 0 && p.size > 0 {
		b.WriteString(` sz="` + itoa(min(int(p.size), 4000)*100) + `"`)
	}
	flag := func(attr string, bit uint32) {
		if p.mask&bit != 0 {
			b.WriteString(" " + attr + `="` + map[bool]string{false: "0", true: "1"}[uint32(p.style)&bit != 0] + `"`)
		}
	}
	flag("b", cfBold)
	flag("i", cfItalic)
	if p.mask&cfUnderline != 0 {
		b.WriteString(` u="` + map[bool]string{false: "none", true: "sng"}[p.style&cfUnderline != 0] + `"`)
	}
	if p.mask&cfPosition != 0 {
		b.WriteString(` baseline="` + itoa(max(min(int(p.position), 100), -100)*1000) + `"`)
	}
	b.WriteByte('>')
	if p.mask&cfColor != 0 {
		if x := textColor(p.color); x != "" {
			b.WriteString("<a:solidFill>" + x + "</a:solidFill>")
		}
	}
	effects := ""
	if p.mask&cfEmboss != 0 && p.style&cfEmboss != 0 {
		effects = `<a:outerShdw dist="12700" dir="2700000"><a:srgbClr val="FFFFFF"/></a:outerShdw>`
		c.approximate("ppt.fills", "embossed text is drawn with a light shadow")
	} else if p.mask&cfShadow != 0 && p.style&cfShadow != 0 {
		effects = `<a:outerShdw dist="38100" dir="2700000"><a:srgbClr val="000000"><a:alpha val="43000"/></a:srgbClr></a:outerShdw>`
	}
	if effects != "" {
		b.WriteString("<a:effectLst>" + effects + "</a:effectLst>")
	}
	face := func(tag string, bit uint32, i uint16) {
		if p.mask&bit != 0 {
			if f := c.font(i); f != "" {
				b.WriteString("<a:" + tag + ` typeface="` + esc(f) + `"/>`)
			}
		}
	}
	if p.mask&cfTypeface == 0 && latin != "" {
		b.WriteString(`<a:latin typeface="` + latin + `"/>`)
	}
	face("latin", cfTypeface, p.font)
	face("ea", cfEATypface, p.ea)
	face("sym", cfSymbol, p.sym)
	b.WriteString(links)
	b.WriteString("</a:" + name + ">")
}

// levelStyleOf returns the formatting of one level of a type of text: what the
// master says over what the document says.
func (c *conversion) levelStyleOf(m *master, kind, level int) levelStyle {
	var s levelStyle
	for _, set := range []map[int]*textStyle{m.styles, c.styles} {
		if t := set[kind]; t != nil && level < t.n {
			s.pf, s.cf = s.pf.under(t.levels[level].pf), s.cf.under(t.levels[level].cf)
		}
	}
	// The centre, half and quarter types only say where they differ.
	base := -1
	switch kind {
	case txCenterTitle:
		base = txTitle
	case txCenterBody, txHalfBody, txQuarterBody:
		base = txBody
	}
	if base >= 0 {
		b := c.levelStyleOf(m, base, level)
		s.pf, s.cf = s.pf.under(b.pf), s.cf.under(b.cf)
		return s
	}
	s.pf, s.cf = s.pf.under(c.pfDefault), s.cf.under(c.cfDefault)
	return s
}

// styleMargins returns the margins a level of a type of text has before the
// paragraph and the ruler of its box are applied.
func (c *conversion) styleMargins(p pfProps, level int) margins {
	var m margins
	if c.ruler.hasLeft[level] {
		m.left = int(c.ruler.left[level])
	}
	if c.ruler.hasIndent[level] {
		m.indent = int(c.ruler.indent[level])
	}
	if p.mask&pfLeftMargin != 0 {
		m.left = int(p.left)
	}
	if p.mask&pfIndent != 0 {
		m.indent = int(p.indent)
	}
	return m
}

// listLevels writes the levels of a list style for a type of text. own leaves
// out what comes from the levels below, for the types that only differ.
func (c *conversion) listLevels(m *master, kind int, own bool) string {
	var b strings.Builder
	for level := range 5 {
		var s levelStyle
		var at *margins
		if own {
			t := m.styles[kind]
			if t == nil || level >= t.n {
				continue
			}
			s = t.levels[level]
			if s.pf.mask&(pfLeftMargin|pfIndent) != 0 {
				x := c.styleMargins(s.pf.under(c.levelStyleOf(m, kind, level).pf), level)
				at = &x
			}
		} else {
			s = c.levelStyleOf(m, kind, level)
			x := c.styleMargins(s.pf, level)
			at = &x
			if s.cf.mask&cfSize == 0 {
				s.cf.mask |= cfSize
				s.cf.size = 18
			}
			if s.cf.mask&cfColor == 0 {
				s.cf.mask |= cfColor
				s.cf.color = 1 << 24 // the text colour of the scheme
			}
			if s.pf.mask&pfHasBullet == 0 {
				s.pf.mask |= pfHasBullet
				s.pf.bulletFlags &^= 1
			} else if s.pf.bulletFlags&1 != 0 && (s.pf.mask&pfBulletChar == 0 || s.pf.bulletChar == 0) {
				s.pf.mask |= pfBulletChar
				s.pf.bulletChar = '•'
			}
		}
		var def strings.Builder
		face := ""
		if !own && s.cf.mask&cfTypeface == 0 {
			face = "+mn-lt"
			if kind == txTitle || kind == txCenterTitle {
				face = "+mj-lt"
			}
		}
		c.characterXML(&def, "defRPr", s.cf, "", face, "")
		c.paragraphXML(&b, "lvl"+strconv.Itoa(level+1)+"pPr", s.pf, level, at, autoNumber{}, def.String())
	}
	return b.String()
}

// fontOf returns the face of the first level of a type of text.
func (c *conversion) fontOf(m *master, kind int) string {
	s := c.levelStyleOf(m, kind, 0)
	if s.cf.mask&cfTypeface != 0 {
		if f := c.font(s.cf.font); f != "" {
			return f
		}
	}
	if len(c.f.fonts) > 0 && c.f.fonts[0] != "" {
		return c.f.fonts[0]
	}
	return "Arial"
}

// sortedUnique sorts the places text is cut at and drops repeats.
func sortedUnique(v []int) []int {
	slices.Sort(v)
	return slices.Compact(v)
}
