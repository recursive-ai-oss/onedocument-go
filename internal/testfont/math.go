package testfont

import (
	"encoding/binary"
	"slices"
	"unicode/utf16"
)

func words(v ...int) []byte {
	var b []byte
	for _, x := range v {
		b = binary.BigEndian.AppendUint16(b, uint16(x))
	}
	return b
}

// MathConstants are the MathConstants of [BuildMath] in the order of the
// table.
var MathConstants = [56]int{
	60, 40, 1500, 1000, 150, 250, 700, 1000, 200, 300, 200, 400, 300, 100, 300, 200, 400, 50, 100, 300, 100, 600,
	500, 700, 400, 650, 150, 250, 400, 600, 100, 100, 500, 600, 600, 700, 80, 150, 50, 80, 150, 100, 100,
	120, 50, 60, 130, 40, 70, 100, 140, 50, 60, 100, -50, 60,
}

type mathGlyph struct {
	char            rune // 0 for a glyph only the MATH table names
	advance, lo, hi int
}

// BuildMath makes a font with a MATH table: ASCII, the italic small letters,
// − ∑ √ and a combining circumflex, as boxes 500 wide and 700 tall. The
// parentheses reach from -250 to 750, with one taller form each, and the
// opening one can be assembled from three parts 1000 tall.
func BuildMath(family string) []byte {
	glyphs := []mathGlyph{{0, 500, 0, 700}}
	ids := map[rune]int{}
	add := func(r rune, advance, lo, hi int) int {
		if r != 0 {
			ids[r] = len(glyphs)
		}
		glyphs = append(glyphs, mathGlyph{r, advance, lo, hi})
		return len(glyphs) - 1
	}
	for r := rune(0x20); r <= 0x7E; r++ {
		if r == '(' || r == ')' {
			add(r, 400, -250, 750)
		} else {
			add(r, 500, 0, 700)
		}
	}
	add(0x0302, 0, 750, 900)
	add(0x210E, 500, 0, 700)
	add(0x2211, 600, 0, 700)
	add(0x2212, 500, 0, 700)
	add(0x221A, 500, 0, 850)
	for r := rune(0x1D44E); r <= 0x1D467; r++ {
		if r != 0x1D455 {
			add(r, 500, 0, 700)
		}
	}
	open, shut := ids['('], ids[')']
	tallOpen, tallShut := add(0, 500, -950, 1450), add(0, 500, -950, 1450)
	bottom, middle, top := add(0, 600, 0, 1000), add(0, 600, 0, 1000), add(0, 600, 0, 1000)

	be := binary.BigEndian
	head := make([]byte, 54)
	be.PutUint32(head, 0x00010000)
	be.PutUint32(head[12:], 0x5F0F3CF5)
	be.PutUint16(head[18:], 1000)
	hhea := make([]byte, 36)
	be.PutUint32(hhea, 0x00010000)
	copy(hhea[4:], words(900, -300, 0))
	be.PutUint16(hhea[34:], uint16(len(glyphs)))
	maxp := make([]byte, 32)
	be.PutUint32(maxp, 0x00010000)
	be.PutUint16(maxp[4:], uint16(len(glyphs)))
	be.PutUint16(maxp[6:], 4)
	be.PutUint16(maxp[8:], 1)

	var hmtx, glyf, loca []byte
	for _, g := range glyphs {
		hmtx = append(hmtx, words(g.advance, 50)...)
		loca = append(loca, words(len(glyf)/2)...)
		// One contour: the four corners of a box.
		x0, x1 := 50, max(100, g.advance-50)
		glyf = append(glyf, words(1, x0, g.lo, x1, g.hi, 3, 0)...)
		glyf = append(glyf, 1, 1, 1, 1)
		glyf = append(glyf, words(x0, x1-x0, 0, x0-x1, g.lo, 0, g.hi-g.lo, 0)...)
	}
	loca = append(loca, words(len(glyf)/2)...)

	// Format 4, one segment a character.
	chars := make([]rune, 0, len(ids))
	for r := range ids {
		chars = append(chars, r)
	}
	slices.Sort(chars)
	var bmp []rune
	for _, r := range chars {
		if r < 0xFFFF {
			bmp = append(bmp, r)
		}
	}
	n := len(bmp) + 1
	four := words(4, 16+8*n, 0, 2*n, 0, 0, 0)
	for _, r := range bmp {
		four = append(four, words(int(r))...)
	}
	four = append(four, words(0xFFFF, 0)...)
	for _, r := range bmp {
		four = append(four, words(int(r))...)
	}
	four = append(four, words(0xFFFF)...)
	for _, r := range bmp {
		four = append(four, words(ids[r]-int(r))...)
	}
	four = append(four, words(1)...)
	four = append(four, make([]byte, 2*n)...)
	twelve := words(12, 0)
	twelve = be.AppendUint32(twelve, uint32(16+12*len(chars)))
	twelve = be.AppendUint32(twelve, 0)
	twelve = be.AppendUint32(twelve, uint32(len(chars)))
	for _, r := range chars {
		twelve = be.AppendUint32(be.AppendUint32(be.AppendUint32(twelve, uint32(r)), uint32(r)), uint32(ids[r]))
	}
	cmap := words(0, 2, 3, 1, 0, 20, 3, 10, 0, 20+len(four))
	cmap = append(append(cmap, four...), twelve...)

	var name []byte
	for _, u := range utf16.Encode([]rune(family)) {
		name = be.AppendUint16(name, u)
	}
	name = append(words(0, 1, 18, 3, 1, 0x409, 1, len(name), 0), name...)

	// MATH: header, constants, then the variants.
	constants := words(MathConstants[0], MathConstants[1], MathConstants[2], MathConstants[3])
	for _, v := range MathConstants[4:55] {
		constants = append(constants, words(v, 0)...)
	}
	constants = append(constants, words(MathConstants[55])...)
	coverage := words(1, 2, open, shut)
	first := words(30, 2, open, 1000, tallOpen, 2400) // assembly after the variants
	first = append(first, make([]byte, 30-len(first))...)
	first = append(first, words(0, 0, 3,
		bottom, 0, 200, 1000, 0,
		middle, 200, 200, 1000, 1,
		top, 200, 0, 1000, 0)...)
	second := words(0, 2, shut, 1000, tallShut, 2400)
	head2 := 14
	variants := words(100, head2, 0, 2, 0, head2+len(coverage), head2+len(coverage)+len(first))
	variants = append(append(append(variants, coverage...), first...), second...)
	math := words(1, 0, 10, 0, 10+len(constants))
	math = append(append(math, constants...), variants...)

	tables := map[string][]byte{"MATH": math, "cmap": cmap, "glyf": glyf, "head": head, "hhea": hhea, "hmtx": hmtx,
		"loca": loca, "maxp": maxp, "name": name}
	return assemble(tables)
}

func assemble(tables map[string][]byte) []byte {
	be := binary.BigEndian
	tags := make([]string, 0, len(tables))
	for t := range tables {
		tags = append(tags, t)
	}
	slices.Sort(tags)
	out := be.AppendUint32(nil, 0x00010000)
	out = append(out, words(len(tags), 0, 0, 0)...)
	offset := 12 + 16*len(tags)
	var body []byte
	for _, t := range tags {
		out = append(out, t...)
		out = be.AppendUint32(out, 0)
		out = be.AppendUint32(out, uint32(offset+len(body)))
		out = be.AppendUint32(out, uint32(len(tables[t])))
		body = append(body, tables[t]...)
		for len(body)%4 != 0 {
			body = append(body, 0)
		}
	}
	return append(out, body...)
}
