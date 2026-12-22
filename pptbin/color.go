package pptbin

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/officeart"
)

// Properties of [MS-ODRAW] 2.3 that are converted.
const (
	opRotation    = 0x004
	opTextLeft    = 0x081
	opTextTop     = 0x082
	opTextRight   = 0x083
	opTextBottom  = 0x084
	opWrapText    = 0x085
	opAnchorText  = 0x087
	opTextFlow    = 0x088
	opTextBools   = 0x0BF
	opGeoTextBool = 0x0FF
	opGeoText     = 0x0C0
	opCropTop     = 0x100
	opCropBottom  = 0x101
	opCropLeft    = 0x102
	opCropRight   = 0x103
	opBlip        = 0x104
	opContrast    = 0x108
	opBrightness  = 0x109
	opGeoLeft     = 0x140
	opGeoTop      = 0x141
	opGeoRight    = 0x142
	opGeoBottom   = 0x143
	opShapePath   = 0x144
	opVertices    = 0x145
	opSegments    = 0x146
	opAdjust      = 0x147 // the first of ten
	opFillType    = 0x180
	opFillColor   = 0x181
	opFillOpacity = 0x182
	opFillBack    = 0x183
	opBackOpacity = 0x184
	opFillBlip    = 0x186
	opFillAngle   = 0x18B
	opFillBools   = 0x1BF
	opLineColor   = 0x1C0
	opLineOpacity = 0x1C1
	opLineWidth   = 0x1CB
	opLineStyle   = 0x1CD
	opLineDash    = 0x1CE
	opStartArrow  = 0x1D0
	opEndArrow    = 0x1D1
	opStartWidth  = 0x1D2
	opStartLength = 0x1D3
	opEndWidth    = 0x1D4
	opEndLength   = 0x1D5
	opLineJoin    = 0x1D6
	opLineCap     = 0x1D7
	opLineBools   = 0x1FF
	opShadowColor = 0x201
	opShadowAlpha = 0x204
	opShadowX     = 0x205
	opShadowY     = 0x206
	opShadowBools = 0x23F
	opName        = 0x380
	opDescription = 0x381
	opTableFlags  = 0x39F
	opTableRows   = 0x3A0
	opGroupBools  = 0x3BF
)

// boolean reads a flag of a boolean property: the low half holds the values and
// the high half says which of them are set.
func boolean(s *officeart.Shape, id uint16, bit uint32, def bool) bool {
	v := s.Value(id, 0)
	if v&(bit<<16) == 0 {
		return def
	}
	return v&bit != 0
}

func has(s *officeart.Shape, id uint16) bool {
	_, ok := s.Properties[id]
	return ok
}

// isSet says whether a flag of a boolean property is set at all.
func isSet(s *officeart.Shape, id uint16, bit uint32) bool { return s.Value(id, 0)&(bit<<16) != 0 }

// scheme is a colour scheme (2.4.17): background, text, shadows, title text,
// fills and three accents, as hexadecimal RGB.
type scheme [8]string

// schemeNames are the theme colours that stand for the entries of a scheme.
var schemeNames = [8]string{"bg1", "tx1", "bg2", "tx2", "accent1", "accent2", "hlink", "folHlink"}

var defaultScheme = scheme{"FFFFFF", "000000", "808080", "000000", "BBE0E3", "333399", "009999", "99CC00"}

func readScheme(page []byte) (scheme, bool) {
	// SlideSchemeColorSchemeAtom has instance 1; the others of this type are
	// the schemes offered for choosing.
	d, ok := instance(page, rtColorScheme, 1)
	if !ok || len(d) < 32 {
		return scheme{}, false
	}
	var s scheme
	for i := range s {
		s[i] = hexRGB(d[4*i], d[4*i+1], d[4*i+2])
	}
	return s, true
}

func hexRGB(r, g, b byte) string {
	const digits = "0123456789ABCDEF"
	return string([]byte{digits[r>>4], digits[r&15], digits[g>>4], digits[g&15], digits[b>>4], digits[b&15]})
}

func alphaXML(alpha int) string {
	if alpha >= 100000 {
		return ""
	}
	return `<a:alpha val="` + strconv.Itoa(max(alpha, 0)) + `"/>`
}

func rgbXML(rgb string, alpha int) string {
	return `<a:srgbClr val="` + rgb + `">` + alphaXML(alpha) + `</a:srgbClr>`
}

func schemeXML(i, alpha int) string {
	return `<a:schemeClr val="` + schemeNames[i] + `">` + alphaXML(alpha) + `</a:schemeClr>`
}

// artColor writes an OfficeArtCOLORREF ([MS-ODRAW] 2.2.2).
func artColor(s *officeart.Shape, v uint32, alpha int) string {
	flags := v >> 24
	switch {
	case flags&0x08 != 0:
		return schemeXML(int(v&0xFF)%8, alpha)
	case flags&0x10 != 0:
		// A system index may name another colour of the shape, to use as it
		// is or changed.
		var base string
		switch v & 0xFF {
		case 0xF0:
			base = artColor(s, s.Value(opFillColor, 0x00FFFFFF)&^0x10000000, alpha)
		case 0xF2:
			base = artColor(s, s.Value(opLineColor, 0)&^0x10000000, alpha)
		case 0xF3:
			base = artColor(s, s.Value(opShadowColor, 0x00808080)&^0x10000000, alpha)
		case 0xF5:
			base = artColor(s, s.Value(opFillBack, 0x00FFFFFF)&^0x10000000, alpha)
		case 0xF1, 0xF7:
			if boolean(s, opFillBools, 0x10, true) {
				base = artColor(s, s.Value(opFillColor, 0x00FFFFFF)&^0x10000000, alpha)
			} else {
				base = artColor(s, s.Value(opLineColor, 0)&^0x10000000, alpha)
			}
		default:
			return rgbXML("000000", alpha)
		}
		// Function 1 darkens and 2 lightens by the parameter out of 255.
		amount := int(v >> 16 & 0xFF)
		var mod string
		switch v >> 8 & 0x0F {
		case 1:
			mod = `<a:shade val="` + strconv.Itoa(amount*100000/255) + `"/>`
		case 2:
			mod = `<a:tint val="` + strconv.Itoa(amount*100000/255) + `"/>`
		default:
			return base
		}
		if strings.HasSuffix(base, `"/>`) {
			i := strings.LastIndex(base, "<a:")
			tag := base[i+1 : i+strings.IndexByte(base[i:], ' ')]
			return base[:len(base)-2] + ">" + mod + "</" + tag + ">"
		}
		i := strings.LastIndex(base, "</a:")
		return base[:i] + mod + base[i:]
	}
	return rgbXML(hexRGB(byte(v), byte(v>>8), byte(v>>16)), alpha)
}

// textColor writes a ColorIndexStruct (2.12.2). It is empty for an undefined
// colour.
func textColor(v uint32) string {
	switch i := v >> 24; {
	case i == 0xFE:
		return rgbXML(hexRGB(byte(v), byte(v>>8), byte(v>>16)), 100000)
	case i < 8:
		return schemeXML(int(i), 100000)
	}
	return ""
}

// fixed reads a 16.16 fixed point number as thousandths of a percent.
func fixed(v uint32) int { return int(math.Round(float64(int32(v)) * 100000 / 65536)) }

func opacity(s *officeart.Shape, id uint16) int {
	return min(max(fixed(s.Value(id, 0x10000)), 0), 100000)
}

// themeXML is a theme made of a colour scheme and the fonts of the titles and
// of the body.
func themeXML(name string, s scheme, major, minor string) string {
	c := func(tag, rgb string) string { return "<a:" + tag + `><a:srgbClr val="` + rgb + `"/></a:` + tag + ">" }
	font := func(tag, face string) string {
		return "<a:" + tag + `><a:latin typeface="` + esc(face) + `"/><a:ea typeface=""/><a:cs typeface=""/></a:` + tag + ">"
	}
	fill := `<a:solidFill><a:schemeClr val="phClr"/></a:solidFill>`
	line := func(w int) string { return `<a:ln w="` + strconv.Itoa(w) + `">` + fill + `</a:ln>` }
	effect := `<a:effectStyle><a:effectLst/></a:effectStyle>`
	return xmlDeclaration + `<a:theme xmlns:a="` + nsA + `" name="` + esc(name) + `"><a:themeElements><a:clrScheme name="` + esc(name) + `">` +
		clrSchemeColors(s, c) + `</a:clrScheme><a:fontScheme name="` + esc(name) + `">` + font("majorFont", major) + font("minorFont", minor) +
		`</a:fontScheme><a:fmtScheme name="Office"><a:fillStyleLst>` + fill + fill + fill + `</a:fillStyleLst><a:lnStyleLst>` +
		line(6350) + line(12700) + line(19050) + `</a:lnStyleLst><a:effectStyleLst>` + effect + effect + effect +
		`</a:effectStyleLst><a:bgFillStyleLst>` + fill + fill + fill + `</a:bgFillStyleLst></a:fmtScheme></a:themeElements></a:theme>`
}

func clrSchemeColors(s scheme, c func(tag, rgb string) string) string {
	return c("dk1", s[1]) + c("lt1", s[0]) + c("dk2", s[3]) + c("lt2", s[2]) + c("accent1", s[4]) + c("accent2", s[5]) +
		c("accent3", s[6]) + c("accent4", s[7]) + c("accent5", s[4]) + c("accent6", s[5]) + c("hlink", s[6]) + c("folHlink", s[7])
}

// themeOverrideXML gives a page its own colour scheme.
func themeOverrideXML(s scheme) string {
	c := func(tag, rgb string) string { return "<a:" + tag + `><a:srgbClr val="` + rgb + `"/></a:` + tag + ">" }
	return xmlDeclaration + `<a:themeOverride xmlns:a="` + nsA + `"><a:clrScheme name="Slide">` + clrSchemeColors(s, c) +
		`</a:clrScheme></a:themeOverride>`
}
