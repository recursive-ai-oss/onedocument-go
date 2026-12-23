package layout

import (
	"reflect"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/internal/testfont"
)

// One cache over many paragraphs gives what a cache for each gives, keeps one
// entry for a stretch that comes again and no entry for a long one.
func TestShapedStretchesAreReused(t *testing.T) {
	fonts := NewFonts()
	if err := fonts.Add(testfont.Build("Calibri")); err != nil {
		t.Fatal(err)
	}
	shared := &setter{fonts, newFontCache()}
	small, large := &Style{Font: "Calibri", Size: Pt(10)}, &Style{Font: "Calibri", Size: Pt(20)}
	wide := &Style{Font: "Calibri", Size: Pt(10), Scale: 150}
	long := strings.Repeat("a long stretch ", 20)
	for i, c := range []struct {
		text    string
		style   *Style
		entries int
	}{
		{"12.50", small, 1}, {"12.50", small, 1}, {"12.50", large, 2}, {"12.50", wide, 3},
		{long, small, 3}, {"total", small, 4}, {"12.50", small, 4},
	} {
		p := Paragraph{Spans: []Span{{Text: c.text, Style: c.style}}}
		got, err := shared.Shape(p)
		if err != nil {
			t.Fatal(err)
		}
		want, err := fonts.Shape(p)
		if err != nil {
			t.Fatal(err)
		}
		if a, b := got.Line(0, Pt(100)), want.Line(0, Pt(100)); !reflect.DeepEqual(a, b) {
			t.Errorf("%d: %q is set differently with a shared cache", i, c.text)
		}
		if n := len(shared.cache.shaped); n != c.entries {
			t.Errorf("%d: %d stretches held, want %d", i, n, c.entries)
		}
		// Set anew with another alignment, without shaping again.
		p.Align = AlignCenter
		centred, _ := fonts.Shape(p)
		aligned, ok := shared.Aligned(got, AlignCenter)
		if !ok || !reflect.DeepEqual(aligned.Line(0, Pt(100)), centred.Line(0, Pt(100))) {
			t.Errorf("%d: %q realigned differs from shaped so", i, c.text)
		}
	}
}
