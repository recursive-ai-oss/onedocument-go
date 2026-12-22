package layout_test

import (
	"testing"

	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
)

// A glyph knows where its characters are in the text of its run, in bytes.
func TestGlyphClusters(t *testing.T) {
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Test")); err != nil {
		t.Fatal(err)
	}
	s, err := fonts.Shape(layout.Paragraph{Spans: []layout.Span{{Text: "\u00e9a", Style: &layout.Style{Font: "Test", Size: layout.Pt(10)}}}})
	if err != nil {
		t.Fatal(err)
	}
	line := s.Line(0, layout.Pt(500))
	if len(line.Runs) != 1 || len(line.Runs[0].Glyphs) != 2 || line.Runs[0].Glyphs[1].Cluster != 2 {
		t.Errorf("%+v", line.Runs)
	}
}
