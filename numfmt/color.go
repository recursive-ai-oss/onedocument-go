package numfmt

import "strconv"

// Color is the colour a section asks for: 0 for none, otherwise 1 to 56, the
// number in [Color n]. The eight named colours are numbers 1 to 8.
type Color uint8

// The named colours.
const (
	Black Color = iota + 1
	White
	Red
	Green
	Blue
	Yellow
	Magenta
	Cyan
)

// palette is the default palette of a workbook, from [Color1] on (ECMA-376
// Part 1, 18.8.27, indexed colours 8 to 63).
var palette = [56]uint32{
	0x000000, 0xffffff, 0xff0000, 0x00ff00, 0x0000ff, 0xffff00, 0xff00ff, 0x00ffff,
	0x800000, 0x008000, 0x000080, 0x808000, 0x800080, 0x008080, 0xc0c0c0, 0x808080,
	0x9999ff, 0x993366, 0xffffcc, 0xccffff, 0x660066, 0xff8080, 0x0066cc, 0xccccff,
	0x000080, 0xff00ff, 0xffff00, 0x00ffff, 0x800080, 0x800000, 0x008080, 0x0000ff,
	0x00ccff, 0xccffff, 0xccffcc, 0xffff99, 0x99ccff, 0xff99cc, 0xcc99ff, 0xffcc99,
	0x3366ff, 0x33cccc, 0x99cc00, 0xffcc00, 0xff9900, 0xff6600, 0x666699, 0x969696,
	0x003366, 0x339966, 0x003300, 0x333300, 0x993300, 0x993366, 0x333399, 0x333333,
}

// RGB returns the colour in the default workbook palette, as 0xRRGGBB, and
// false for no colour. A workbook that redefines its palette changes what the
// numbers mean: look up index c+7 in its indexed colours.
func (c Color) RGB() (uint32, bool) {
	if c == 0 || int(c) > len(palette) {
		return 0, false
	}
	return palette[c-1], true
}

// String returns the code of the colour, such as "Red" or "Color10", and ""
// for none.
func (c Color) String() string {
	if c == 0 {
		return ""
	}
	if c <= Cyan {
		return [...]string{"Black", "White", "Red", "Green", "Blue", "Yellow", "Magenta", "Cyan"}[c-1]
	}
	return "Color" + strconv.Itoa(int(c))
}
