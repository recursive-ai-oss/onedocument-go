// Package testfont builds fonts for tests.
package testfont

import (
	"encoding/binary"
	"unicode/utf16"
)

// Build makes a TrueType font with round metrics: every character from
// space to the tilde advances half an em, and a line is 1.2 em with its
// baseline 0.9 em below its top. Its glyphs have no outlines.
func Build(family string) []byte { return build(family, nil, false) }

// BuildOutlined is [Build] with glyphs that are drawn: each character but the
// space is a box from 0.05 to 0.45 em across, from the baseline to 0.7 em.
func BuildOutlined(family string) []byte { return build(family, nil, true) }

// BuildRights is [Build] with an OS/2 table that states the embedding rights
// of fsType.
func BuildRights(family string, fsType uint16) []byte {
	os2 := make([]byte, 96)
	binary.BigEndian.PutUint16(os2, 3)
	binary.BigEndian.PutUint16(os2[4:], 400)
	binary.BigEndian.PutUint16(os2[8:], fsType)
	return build(family, os2, false)
}

func build(family string, os2 []byte, outlined bool) []byte {
	const first, last, glyphs = 0x20, 0x7E, 0x7E - 0x20 + 2
	be := binary.BigEndian
	head := make([]byte, 54)
	be.PutUint32(head, 0x00010000)
	be.PutUint32(head[12:], 0x5F0F3CF5)
	be.PutUint16(head[18:], 1000) // units per em
	be.PutUint16(head[50:], 0)    // short offsets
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
	// One segment for the characters and the closing one.
	sub := words(4, 32, 0, 4, 4, 1, 0, last, 0xFFFF, 0, first, 0xFFFF, 1-first, 1, 0, 0)
	cmap := append(words(0, 1, 3, 1, 0, 12), sub...)
	var name []byte
	for _, u := range utf16.Encode([]rune(family)) {
		name = be.AppendUint16(name, u)
	}
	name = append(words(0, 1, 18, 3, 1, 0x409, 1, len(name), 0), name...)

	glyf, loca := []byte{}, make([]byte, 2*(glyphs+1))
	if outlined {
		// One contour of four points, each on the curve.
		box := append(words(1, 50, 0, 450, 700, 3, 0), 1, 1, 1, 1)
		box = append(box, words(50, 400, 0, -400, 0, 0, 700, 0)...)
		for g := range glyphs {
			// The first glyph is that of no character, the next of the space.
			if g > 1 {
				glyf = append(glyf, box...)
			}
			be.PutUint16(loca[2*(g+1):], uint16(len(glyf)/2))
		}
		be.PutUint16(maxp[6:], 4) // points
		be.PutUint16(maxp[8:], 1) // contours
	}
	tables := map[string][]byte{"cmap": cmap, "glyf": glyf, "head": head, "hhea": hhea, "hmtx": hmtx,
		"loca": loca, "maxp": maxp, "name": name}
	if os2 != nil {
		tables["OS/2"] = os2
	}
	return assemble(tables)
}
