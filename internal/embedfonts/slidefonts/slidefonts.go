// Package slidefonts puts the fonts a presentation embeds in front of a font set.
package slidefonts

import (
	"recursiveai.org/go/onedocument/internal/embedfonts"
	"recursiveai.org/go/onedocument/internal/textcore"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/presentation"
)

// Prefer is [embedfonts.Prefer] for the fonts d embeds.
func Prefer(d *presentation.Presentation, f *layout.Fonts) (set *layout.Fonts, refused bool) {
	var faces []textcore.FontFace
	for _, e := range d.EmbeddedFonts() {
		faces = append(faces, textcore.FontFace{Data: e.Data, Family: e.Family, Bold: e.Bold, Italic: e.Italic})
	}
	return embedfonts.Prefer(faces, f)
}
