// Package eot reads the fonts of Embedded OpenType files, as presentations embed
// them (ECMA-376 Part 1, 15.2.13; W3C Member Submissions "Embedded OpenType"
// and "MicroType Express"). The bytes come from files and are not trusted.
package eot

import (
	"encoding/binary"
	"errors"
)

// Flags of the header.
const (
	compressed = 0x00000004
	encrypted  = 0x10000000
)

// MaxFont bounds what one font expands to.
const MaxFont = 64 << 20

var errDamaged = errors.New("eot: damaged font")

// Is reports whether data is an Embedded OpenType file: the magic number 0x504C
// follows 34 bytes of header.
func Is(data []byte) bool {
	return len(data) >= 82 && binary.LittleEndian.Uint16(data[34:]) == 0x504c
}

// Font returns the TrueType font of an Embedded OpenType file. A compressed
// font comes without the tables that only hint its glyphs or speed up a device
// (cvt, fpgm, prep, hdmx, VDMX) and without instructions: its outlines and
// metrics are whole.
func Font(data []byte) ([]byte, error) {
	if !Is(data) {
		return nil, errDamaged
	}
	// The font is the last thing of the structure, in every version of it.
	end, size := int64(binary.LittleEndian.Uint32(data)), int64(binary.LittleEndian.Uint32(data[4:]))
	if end > int64(len(data)) || size > end-82 || size <= 0 || size > MaxFont {
		return nil, errDamaged
	}
	font := data[end-size : end]
	flags := binary.LittleEndian.Uint32(data[12:])
	if flags&encrypted != 0 {
		plain := make([]byte, len(font))
		for i, b := range font {
			plain[i] = b ^ 0x50
		}
		font = plain
	}
	if flags&compressed == 0 {
		return font, nil
	}
	// The header of MicroType Express: a version, the copy limit and the
	// offsets of the second and third blocks. The first block holds the tables
	// and the outlines; the others hold only instructions.
	if len(font) < 10 {
		return nil, errDamaged
	}
	second := int(font[4])<<16 | int(font[5])<<8 | int(font[6])
	if second < 10 || second > len(font) {
		return nil, errDamaged
	}
	tables, err := unpack(font[10:second], font[0])
	if err != nil {
		return nil, err
	}
	return rebuild(tables)
}
