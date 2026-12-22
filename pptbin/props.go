package pptbin

import "recursiveai.org/go/onedocument/internal/officeart"

// cursor reads the fields of a variable structure. Reading past the end makes
// every later read zero and sets short.
type cursor struct {
	b     []byte
	short bool
}

func (c *cursor) take(n int) []byte {
	if c.short || n < 0 || n > len(c.b) {
		c.short = true
		return nil
	}
	v := c.b[:n]
	c.b = c.b[n:]
	return v
}

func (c *cursor) u16() uint16 {
	if v := c.take(2); v != nil {
		return le.Uint16(v)
	}
	return 0
}

func (c *cursor) u32() uint32 {
	if v := c.take(4); v != nil {
		return le.Uint32(v)
	}
	return 0
}

// The bits of PFMasks (2.9.21).
const (
	pfHasBullet      = 1 << 0
	pfBulletHasFont  = 1 << 1
	pfBulletHasColor = 1 << 2
	pfBulletHasSize  = 1 << 3
	pfBulletFont     = 1 << 4
	pfBulletColor    = 1 << 5
	pfBulletSize     = 1 << 6
	pfBulletChar     = 1 << 7
	pfLeftMargin     = 1 << 8
	pfIndent         = 1 << 10
	pfAlign          = 1 << 11
	pfLineSpacing    = 1 << 12
	pfSpaceBefore    = 1 << 13
	pfSpaceAfter     = 1 << 14
	pfDefaultTab     = 1 << 15
	pfFontAlign      = 1 << 16
	pfWrap           = 7 << 17
	pfTabStops       = 1 << 20
	pfDirection      = 1 << 21
	pfBulletBlip     = 1 << 23
	pfBulletScheme   = 1 << 24
	pfHasScheme      = 1 << 25
	pfFlagBits       = pfHasBullet | pfBulletHasFont | pfBulletHasColor | pfBulletHasSize
)

type tabStop struct{ position, kind uint16 }

// pfProps is a TextPFException (2.9.20): the paragraph properties the mask
// says are set.
type pfProps struct {
	mask                uint32
	bulletFlags         uint16
	bulletChar          uint16
	bulletFont          uint16
	bulletSize          int16
	bulletColor         uint32
	align               uint16
	line, before, after int16
	left, indent        int16
	defaultTab          uint16
	tabs                []tabStop
	fontAlign           uint16
	direction           uint16
}

func (c *cursor) pf() pfProps {
	p := pfProps{mask: c.u32()}
	m := p.mask
	if m&pfFlagBits != 0 {
		p.bulletFlags = c.u16()
	}
	if m&pfBulletChar != 0 {
		p.bulletChar = c.u16()
	}
	if m&pfBulletFont != 0 {
		p.bulletFont = c.u16()
	}
	if m&pfBulletSize != 0 {
		p.bulletSize = int16(c.u16())
	}
	if m&pfBulletColor != 0 {
		p.bulletColor = c.u32()
	}
	if m&pfAlign != 0 {
		p.align = c.u16()
	}
	if m&pfLineSpacing != 0 {
		p.line = int16(c.u16())
	}
	if m&pfSpaceBefore != 0 {
		p.before = int16(c.u16())
	}
	if m&pfSpaceAfter != 0 {
		p.after = int16(c.u16())
	}
	if m&pfLeftMargin != 0 {
		p.left = int16(c.u16())
	}
	if m&pfIndent != 0 {
		p.indent = int16(c.u16())
	}
	if m&pfDefaultTab != 0 {
		p.defaultTab = c.u16()
	}
	if m&pfTabStops != 0 {
		p.tabs = c.tabStops()
	}
	if m&pfFontAlign != 0 {
		p.fontAlign = c.u16()
	}
	if m&pfWrap != 0 {
		c.u16()
	}
	if m&pfDirection != 0 {
		p.direction = c.u16()
	}
	return p
}

// tabStops is TabStops (2.9.23).
func (c *cursor) tabStops() []tabStop {
	n := int(c.u16())
	b := c.take(4 * n)
	out := make([]tabStop, len(b)/4)
	for i := range out {
		out[i] = tabStop{le.Uint16(b[4*i:]), le.Uint16(b[4*i+2:])}
	}
	return out
}

// under fills what p does not set from base.
func (p pfProps) under(base pfProps) pfProps {
	take := base.mask &^ p.mask
	flags := uint16(take & pfFlagBits)
	p.bulletFlags = p.bulletFlags&uint16(p.mask&pfFlagBits) | base.bulletFlags&flags
	p.mask |= take
	if take&pfBulletChar != 0 {
		p.bulletChar = base.bulletChar
	}
	if take&pfBulletFont != 0 {
		p.bulletFont = base.bulletFont
	}
	if take&pfBulletSize != 0 {
		p.bulletSize = base.bulletSize
	}
	if take&pfBulletColor != 0 {
		p.bulletColor = base.bulletColor
	}
	if take&pfAlign != 0 {
		p.align = base.align
	}
	if take&pfLineSpacing != 0 {
		p.line = base.line
	}
	if take&pfSpaceBefore != 0 {
		p.before = base.before
	}
	if take&pfSpaceAfter != 0 {
		p.after = base.after
	}
	if take&pfLeftMargin != 0 {
		p.left = base.left
	}
	if take&pfIndent != 0 {
		p.indent = base.indent
	}
	if take&pfDefaultTab != 0 {
		p.defaultTab = base.defaultTab
	}
	if take&pfTabStops != 0 {
		p.tabs = base.tabs
	}
	if take&pfFontAlign != 0 {
		p.fontAlign = base.fontAlign
	}
	if take&pfDirection != 0 {
		p.direction = base.direction
	}
	return p
}

// The bits of CFMasks (2.9.15). The first ten say which bits of CFStyle
// (2.9.16) are set.
const (
	cfBold      = 1 << 0
	cfItalic    = 1 << 1
	cfUnderline = 1 << 2
	cfShadow    = 1 << 4
	cfEmboss    = 1 << 9
	cfStyleBits = cfBold | cfItalic | cfUnderline | cfShadow | 1<<5 | 1<<7 | cfEmboss
	cfHasStyle  = 0xF << 10
	cfTypeface  = 1 << 16
	cfSize      = 1 << 17
	cfColor     = 1 << 18
	cfPosition  = 1 << 19
	cfPP10      = 1 << 20
	cfEATypface = 1 << 21
	cfANSIFace  = 1 << 22
	cfSymbol    = 1 << 23
)

// cfProps is a TextCFException (2.9.14).
type cfProps struct {
	mask          uint32
	style         uint16
	font, ea, sym uint16
	size          int16
	color         uint32
	position      int16
}

func (c *cursor) cf() cfProps {
	p := cfProps{mask: c.u32()}
	m := p.mask
	if m&(cfStyleBits|cfHasStyle) != 0 {
		p.style = c.u16()
	}
	if m&cfTypeface != 0 {
		p.font = c.u16()
	}
	if m&cfEATypface != 0 {
		p.ea = c.u16()
	}
	if m&cfANSIFace != 0 {
		c.u16()
	}
	if m&cfSymbol != 0 {
		p.sym = c.u16()
	}
	if m&cfSize != 0 {
		p.size = int16(c.u16())
	}
	if m&cfColor != 0 {
		p.color = c.u32()
	}
	if m&cfPosition != 0 {
		p.position = int16(c.u16())
	}
	return p
}

// pp9 is the index of the run's additional formatting (2.9.16, pp9rt).
func (p cfProps) pp9() int {
	if p.mask&(cfStyleBits|cfHasStyle) == 0 {
		return 0
	}
	return int(p.style >> 10 & 0xF)
}

func (p cfProps) under(base cfProps) cfProps {
	take := base.mask &^ p.mask
	bits := uint16(take & cfStyleBits)
	p.style = p.style&^bits | base.style&bits
	p.mask |= take
	if take&cfTypeface != 0 {
		p.font = base.font
	}
	if take&cfEATypface != 0 {
		p.ea = base.ea
	}
	if take&cfSymbol != 0 {
		p.sym = base.sym
	}
	if take&cfSize != 0 {
		p.size = base.size
	}
	if take&cfColor != 0 {
		p.color = base.color
	}
	if take&cfPosition != 0 {
		p.position = base.position
	}
	return p
}

// lang is what TextSIException (2.9.32) says about the language of text.
type lang struct{ lid, alt uint16 }

func (c *cursor) si() lang {
	m := c.u32()
	var l lang
	if m&0x001 != 0 {
		c.u16() // spelling
	}
	if m&0x002 != 0 {
		l.lid = c.u16()
	}
	if m&0x004 != 0 {
		l.alt = c.u16()
	}
	if m&0x040 != 0 {
		c.u16() // bidirectional
	}
	if m&0x020 != 0 {
		c.u32()
	}
	if m&0x200 != 0 {
		c.take(4 * int(min(c.u32(), 1<<20)))
	}
	return l
}

// ruler is a TextRuler (2.9.30): margins and indents by level.
type ruler struct {
	left, indent       [5]int16
	hasLeft, hasIndent [5]bool
	tabs               []tabStop
}

func readRuler(b []byte) ruler {
	c := &cursor{b: b}
	var r ruler
	m := c.u32()
	if m&0x2 != 0 {
		c.u16() // cLevels
	}
	if m&0x1 != 0 {
		c.u16() // default tab size
	}
	if m&0x4 != 0 {
		r.tabs = c.tabStops()
	}
	for i := range 5 {
		if m&(1<<(3+i)) != 0 {
			r.left[i], r.hasLeft[i] = int16(c.u16()), !c.short
		}
		if m&(1<<(8+i)) != 0 {
			r.indent[i], r.hasIndent[i] = int16(c.u16()), !c.short
		}
	}
	return r
}

// style is the formatting of one level of a master style.
type levelStyle struct {
	pf pfProps
	cf cfProps
}

// masterStyle reads a TextMasterStyleAtom (2.9.35). The instance is the text
// type; those from five on say which level each entry is for.
func masterStyle(r record) (levels [5]levelStyle, n int) {
	c := &cursor{b: r.Data}
	count := int(min(c.u16(), 5))
	for i := range count {
		level := i
		if r.Instance >= 5 {
			level = int(c.u16())
		}
		s := levelStyle{pf: c.pf()}
		s.cf = c.cf()
		if c.short || level < 0 || level >= 5 {
			break
		}
		levels[level], n = s, max(n, level+1)
	}
	return levels, n
}

// masterStyles reads the master styles among the records of b by text type.
func masterStyles(b []byte, into map[int]*textStyle) {
	for r := range officeart.Records(b) {
		if r.Type != rtTextMasterStyle || r.Instance > 8 {
			continue
		}
		levels, n := masterStyle(r)
		into[r.Instance] = &textStyle{levels: levels, n: n}
	}
}

// textStyle is the master style of one type of text.
type textStyle struct {
	levels [5]levelStyle
	n      int
}
