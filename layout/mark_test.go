package layout_test

import (
	"testing"

	"recursiveai.org/go/onedocument/layout"
)

// Small text without a paragraph mark is as tall as its own font makes it; an
// empty paragraph, and one that states a larger mark, are not.
func TestLineHeightWithoutMark(t *testing.T) {
	fonts := fonts(t)
	height := func(p layout.Paragraph) layout.Length {
		shaped, err := fonts.Shape(p)
		if err != nil {
			t.Fatal(err)
		}
		return shaped.Line(0, layout.Pt(500)).Height
	}
	small := &layout.Style{Size: layout.Pt(5)}
	bare := height(layout.Paragraph{Spans: []layout.Span{{Text: "a", Style: small}}})
	marked := height(layout.Paragraph{Spans: []layout.Span{{Text: "a", Style: small}}, Mark: small})
	if bare != marked {
		t.Errorf("without a mark %v, with the text's own %v", bare, marked)
	}
	if empty := height(layout.Paragraph{}); empty <= bare {
		t.Errorf("an empty paragraph is %v high", empty)
	}
	large := &layout.Style{Size: layout.Pt(20)}
	if got := height(layout.Paragraph{Spans: []layout.Span{{Text: "a", Style: small}}, Mark: large}); got <= 2*bare {
		t.Errorf("with a large mark %v", got)
	}
}
