// Package embedfonts puts the fonts a file embeds in front of a font set. Its
// subpackages take them from each kind of file, so that laying out one kind
// does not link the model of another.
package embedfonts

import (
	"encoding/binary"

	"recursiveai.org/go/onedocument/internal/textcore"
	"recursiveai.org/go/onedocument/internal/textset"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onefont"
)

// maxFaces bounds the embedded fonts of one document that are used.
const maxFaces = 256

// Prefer returns a set in which the embedded fonts, all, serve their own
// families before the fonts of f. A font whose embedding rights do not let it
// go into what is made from the document is left out, and refused says so. The
// bytes come from the file and are not trusted.
func Prefer(all []textcore.FontFace, f *layout.Fonts) (set *layout.Fonts, refused bool) {
	var faces []textcore.FontFace
	for _, face := range all {
		if len(faces) == maxFaces {
			break
		}
		if !permitted(face.Data) {
			refused = true
			continue
		}
		faces = append(faces, face)
	}
	if faces == nil {
		return f, refused
	}
	return textset.Prefer(f, faces...), refused
}

// permitted reads fsType of the OS/2 table. Output embeds a subset of the
// outlines of a font, so the font must not be of restricted licence (bit 1
// alone; with other permission bits the least restrictive holds), forbid
// subsetting (bit 8) or allow bitmaps only (bit 9).
func permitted(data []byte) bool {
	face, err := onefont.Parse(data)
	if err != nil {
		return true // not a font: the set passes it over
	}
	t := face.Table(onefont.MakeTag("OS/2"))
	if len(t) < 10 {
		return true
	}
	rights := binary.BigEndian.Uint16(t[8:])
	return rights&0x000E != 0x0002 && rights&0x0300 == 0
}
