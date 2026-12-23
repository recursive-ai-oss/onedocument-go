package pages_test

import (
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/internal/testdoc"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/pages"
)

// Painting uses the fonts a document embeds, as far as their rights allow.
func TestPaintEmbeddedFonts(t *testing.T) {
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Calibri")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		rights  uint16
		without bool
		want    string
	}{{0, false, "Inner"}, {0, true, "Calibri"}, {2, false, "Calibri"}} {
		options := []render.Option{render.WithFonts(fonts)}
		if c.without {
			options = append(options, render.WithoutEmbeddedFonts())
		}
		painted, err := pages.Paint(testdoc.Embedding(t, testfont.BuildRights("Inner", c.rights)), options...)
		if err != nil {
			t.Fatal(err)
		}
		var svg strings.Builder
		if err := painted.WriteSVG(&svg, 0, render.SVGOptions{}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(svg.String(), c.want) || painted.Has(render.EmbeddedFontRefused) != (c.rights == 2) {
			t.Errorf("rights %d, without %v: %v %s", c.rights, c.without, painted.Conditions, svg.String())
		}
	}
}
