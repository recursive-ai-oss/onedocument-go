// Package embedfonts puts the fonts a document or presentation embeds in front of a font set.
package embedfonts

import (
	"encoding/binary"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onefont"
)

// maxFaces bounds the embedded fonts of one document that are used.
const maxFaces = 256

// Prefer returns a set in which the fonts d embeds serve their own families
// before the fonts of f. A font whose embedding rights do not let it go into
// what is made from the document is left out, and refused says so. The bytes
// come from the file and are not trusted.
func Prefer(d *document.Document, f *layout.Fonts) (set *layout.Fonts, refused bool) {
	var faces []layout.FontFace
	for _, e := range d.EmbeddedFonts() {
		faces = append(faces, layout.FontFace{Data: e.Data, Family: e.Family, Bold: e.Bold, Italic: e.Italic})
	}
	return prefer(faces, f)
}

// PreferSlides is [Prefer] for the fonts a presentation embeds.
func PreferSlides(p *presentation.Presentation, f *layout.Fonts) (set *layout.Fonts, refused bool) {
	var faces []layout.FontFace
	for _, e := range p.EmbeddedFonts() {
		faces = append(faces, layout.FontFace{Data: e.Data, Family: e.Family, Bold: e.Bold, Italic: e.Italic})
	}
	return prefer(faces, f)
}

func prefer(all []layout.FontFace, f *layout.Fonts) (set *layout.Fonts, refused bool) {
	var faces []layout.FontFace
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
	return f.Preferring(faces...), refused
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
