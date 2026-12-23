package testfont

import (
	"encoding/binary"
	"unicode/utf16"
)

// BuildLigature makes a font like [Build] with the Hebrew letters too, and a
// GSUB table that requires "f" and "i" to be one glyph.
func BuildLigature(family string) []byte {
	const ascii, hebrew = 0x7E - 0x20 + 1, 0x5EA - 0x5D0 + 1
	// The missing glyph, the characters and the ligature.
	const glyphs = 1 + ascii + hebrew + 1
	be := binary.BigEndian
	head := make([]byte, 54)
	be.PutUint32(head, 0x00010000)
	be.PutUint32(head[12:], 0x5F0F3CF5)
	be.PutUint16(head[18:], 1000) // units per em
	hhea := make([]byte, 36)
	be.PutUint32(hhea, 0x00010000)
	copy(hhea[4:], words(900, -300, 0))
	be.PutUint16(hhea[34:], glyphs)
	var hmtx []byte
	for range glyphs {
		hmtx = append(hmtx, words(500, 0)...)
	}
	maxp := make([]byte, 32)
	be.PutUint32(maxp, 0x00010000)
	be.PutUint16(maxp[4:], glyphs)
	// Segments for ASCII, Hebrew and the closing one.
	sub := words(4, 40, 0, 6, 4, 1, 2,
		0x7E, 0x5EA, 0xFFFF, 0,
		0x20, 0x5D0, 0xFFFF,
		1-0x20, 1+ascii-0x5D0, 1,
		0, 0, 0)
	cmap := append(words(0, 1, 3, 1, 0, 12), sub...)
	var name []byte
	for _, u := range utf16.Encode([]rune(family)) {
		name = be.AppendUint16(name, u)
	}
	name = append(words(0, 1, 18, 3, 1, 0x409, 1, len(name), 0), name...)

	// ISO/IEC 14496-22: the header, then the script, feature and lookup lists.
	gsub := words(1, 0, 10, 36, 50)
	gsub = append(gsub, words(1)...)
	gsub = append(gsub, "latn"...)
	gsub = append(gsub, words(8, 4, 0, 0, 0xFFFF, 1, 0)...)
	gsub = append(gsub, make([]byte, 36-len(gsub))...)
	gsub = append(gsub, words(1)...)
	gsub = append(gsub, "rlig"...)
	gsub = append(gsub, words(8, 0, 1, 0)...)
	gsub = append(gsub, make([]byte, 50-len(gsub))...)
	const f, i = 'f' - 0x20 + 1, 'i' - 0x20 + 1
	// One lookup of type 4, ligature substitution, with its coverage last.
	gsub = append(gsub, words(1, 4, 4, 0, 1, 8, 1, 18, 1, 8, 1, 4, glyphs-1, 2, i, 1, 1, f)...)

	tables := map[string][]byte{"GSUB": gsub, "cmap": cmap, "glyf": {}, "head": head, "hhea": hhea, "hmtx": hmtx,
		"loca": make([]byte, 2*(glyphs+1)), "maxp": maxp, "name": name}
	return assemble(tables)
}
