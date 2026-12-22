package onedocument_test

import (
	"encoding/binary"
	"slices"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/layout"
)

// testFont builds a TrueType font with round metrics: every character from
// space to the tilde advances half an em, and a line is 1.2 em with its
// baseline 0.9 em below its top. Its glyphs have no outlines.
func testFont(family string) []byte {
	const first, last, glyphs = 0x20, 0x7E, 0x7E - 0x20 + 2
	be := binary.BigEndian
	words := func(v ...int) []byte {
		var b []byte
		for _, x := range v {
			b = be.AppendUint16(b, uint16(x))
		}
		return b
	}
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

	tables := map[string][]byte{"cmap": cmap, "glyf": {}, "head": head, "hhea": hhea, "hmtx": hmtx,
		"loca": make([]byte, 2*(glyphs+1)), "maxp": maxp, "name": name}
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

func exampleFonts() *layout.Fonts {
	fonts := layout.NewFonts()
	if err := fonts.Add(testFont("Calibri")); err != nil {
		panic(err)
	}
	return fonts
}
