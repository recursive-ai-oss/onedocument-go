package spreadsheet

import (
	"math"
	"strconv"

	"recursiveai.org/go/onedocument/markup"
)

// ColorKind says how a [Color] is given.
type ColorKind uint8

// The kinds of colour.
const (
	NoColor ColorKind = iota
	RGBColor
	ThemeColor
	IndexedColor
	AutoColor
)

// Color is a colour as a style holds it (ECMA-376 Part 1, 18.8.3). The zero
// value is no colour. [Styles.ResolveColor] gives what it looks like.
type Color struct {
	Kind ColorKind
	// Value is 0xAARRGGBB for RGBColor, and the number of the theme or palette
	// colour for ThemeColor and IndexedColor.
	Value uint32
	// Tint lightens (above 0) or darkens (below 0) the colour, from -1 to 1.
	Tint float64
}

// RGB returns an opaque colour given as 0xRRGGBB.
func RGB(rgb uint32) Color { return Color{Kind: RGBColor, Value: 0xFF000000 | rgb} }

// Theme returns a colour of the workbook's theme: 0 and 1 are the light and
// dark background, 2 and 3 the second pair, 4 to 9 the accents, 10 and 11 the
// hyperlink colours.
func Theme(index int, tint float64) Color {
	return Color{Kind: ThemeColor, Value: uint32(index), Tint: tint}
}

// Indexed returns a colour of the workbook's palette.
func Indexed(index int) Color { return Color{Kind: IndexedColor, Value: uint32(index)} }

func parseColor(n markup.Node) Color {
	if n.IsZero() {
		return Color{}
	}
	c := Color{Tint: attrFloat(n, "tint", 0)}
	switch {
	case attr(n, "rgb") != "":
		v, err := strconv.ParseUint(attr(n, "rgb"), 16, 32)
		if err != nil {
			return Color{}
		}
		if len(attr(n, "rgb")) == 6 {
			v |= 0xFF000000
		}
		c.Kind, c.Value = RGBColor, uint32(v)
	case attr(n, "theme") != "":
		c.Kind, c.Value = ThemeColor, uint32(attrInt(n, "theme", 0))
	case attr(n, "indexed") != "":
		c.Kind, c.Value = IndexedColor, uint32(attrInt(n, "indexed", 0))
	case attrBool(n, "auto", false):
		c.Kind = AutoColor
	default:
		return Color{}
	}
	return c
}

func colorElem(name string, c Color) *elem {
	e := el(name)
	switch c.Kind {
	case NoColor:
		return nil
	case RGBColor:
		const hex = "0123456789ABCDEF"
		var b [8]byte
		for i := range b {
			b[i] = hex[c.Value>>(28-4*i)&15]
		}
		e.set("rgb", string(b[:]))
	case ThemeColor:
		e.set("theme", strconv.FormatUint(uint64(c.Value), 10))
	case IndexedColor:
		e.set("indexed", strconv.FormatUint(uint64(c.Value), 10))
	case AutoColor:
		e.set("auto", "1")
	}
	if c.Tint != 0 {
		e.set("tint", strconv.FormatFloat(c.Tint, 'f', -1, 64))
	}
	return e
}

// The default palette of ECMA-376 Part 1, 18.8.27, followed by the system
// foreground and background.
var defaultPalette = [66]uint32{
	0x000000, 0xFFFFFF, 0xFF0000, 0x00FF00, 0x0000FF, 0xFFFF00, 0xFF00FF, 0x00FFFF,
	0x000000, 0xFFFFFF, 0xFF0000, 0x00FF00, 0x0000FF, 0xFFFF00, 0xFF00FF, 0x00FFFF,
	0x800000, 0x008000, 0x000080, 0x808000, 0x800080, 0x008080, 0xC0C0C0, 0x808080,
	0x9999FF, 0x993366, 0xFFFFCC, 0xCCFFFF, 0x660066, 0xFF8080, 0x0066CC, 0xCCCCFF,
	0x000080, 0xFF00FF, 0xFFFF00, 0x00FFFF, 0x800080, 0x800000, 0x008080, 0x0000FF,
	0x00CCFF, 0xCCFFFF, 0xCCFFCC, 0xFFFF99, 0x99CCFF, 0xFF99CC, 0xCC99FF, 0xFFCC99,
	0x3366FF, 0x33CCCC, 0x99CC00, 0xFFCC00, 0xFF9900, 0xFF6600, 0x666699, 0x969696,
	0x003366, 0x339966, 0x003300, 0x333300, 0x993300, 0x993366, 0x333399, 0x333333,
	0x000000, 0xFFFFFF,
}

// ResolveColor returns a colour as 0xAARRGGBB, looking up the palette and the
// theme and applying the tint. It reports false for no colour, the automatic
// colour and numbers that name no colour.
func (s *Styles) ResolveColor(c Color) (argb uint32, ok bool) {
	switch c.Kind {
	case RGBColor:
		argb = c.Value
	case ThemeColor:
		theme := s.wb.themeColors()
		if int(c.Value) >= len(theme) {
			return 0, false
		}
		argb = 0xFF000000 | theme[c.Value]
	case IndexedColor:
		if int(c.Value) < len(s.palette) {
			argb = 0xFF000000 | s.palette[c.Value]
		} else if int(c.Value) < len(defaultPalette) {
			argb = 0xFF000000 | defaultPalette[c.Value]
		} else {
			return 0, false
		}
	default:
		return 0, false
	}
	if c.Tint != 0 {
		argb = argb&0xFF000000 | tint(argb&0xFFFFFF, max(-1, min(1, c.Tint)))
	}
	return argb, true
}

// tint changes the lightness of a colour in HLS space (ECMA-376 Part 1,
// 18.3.1.15).
func tint(rgb uint32, t float64) uint32 {
	r, g, b := float64(rgb>>16&255)/255, float64(rgb>>8&255)/255, float64(rgb&255)/255
	hi, lo := max(r, g, b), min(r, g, b)
	l := float64(hi+lo) / 2
	var h, sat float64
	if d := hi - lo; d > 0 {
		if l < 0.5 {
			sat = d / float64(hi+lo)
		} else {
			sat = d / float64(2-hi-lo)
		}
		switch hi {
		case r:
			h = float64(g-b) / d
		case g:
			h = float64(b-r)/d + 2
		default:
			h = float64(r-g)/d + 4
		}
		if h < 0 {
			h += 6
		}
		h /= 6
	}
	if t < 0 {
		l = float64(l * (1 + t))
	} else {
		l = float64(l*(1-t)) + t
	}
	var q float64
	if l < 0.5 {
		q = float64(l * (1 + sat))
	} else {
		q = l + sat - float64(l*sat)
	}
	p := float64(2*l) - q
	channel := func(h float64) uint32 {
		h -= math.Floor(h)
		v := p
		switch {
		case h < 1.0/6:
			v = p + float64((q-p)*6*h)
		case h < 0.5:
			v = q
		case h < 2.0/3:
			v = p + float64((q-p)*(2.0/3-h)*6)
		}
		return uint32(math.Round(max(0, min(1, v)) * 255))
	}
	return channel(h+1.0/3)<<16 | channel(h)<<8 | channel(h-1.0/3)
}
