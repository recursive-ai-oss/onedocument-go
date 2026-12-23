// Package docfonts puts the fonts a word-processing document embeds in front of a font set.
package docfonts

import (
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/embedfonts"
	"recursiveai.org/go/onedocument/internal/textcore"
	"recursiveai.org/go/onedocument/layout"
)

// Prefer is [embedfonts.Prefer] for the fonts d embeds.
func Prefer(d *document.Document, f *layout.Fonts) (set *layout.Fonts, refused bool) {
	var faces []textcore.FontFace
	for _, e := range d.EmbeddedFonts() {
		faces = append(faces, textcore.FontFace{Data: e.Data, Family: e.Family, Bold: e.Bold, Italic: e.Italic})
	}
	return embedfonts.Prefer(faces, f)
}
