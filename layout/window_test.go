package layout

import (
	"reflect"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/internal/testfont"
)

// A paragraph too long to shape at once breaks as it would shaped whole.
func TestLongParagraphBreaksAsWhole(t *testing.T) {
	fonts := NewFonts()
	if err := fonts.Add(testfont.Build("Test")); err != nil {
		t.Fatal(err)
	}
	small, large := &Style{Font: "Test", Size: 10 * Point}, &Style{Font: "Test", Size: 14 * Point}
	p := Paragraph{FirstLine: 20 * Point, Align: AlignJustify, Label: &Label{Text: "1.", Style: small}}
	// Spans longer and shorter than a stretch, with letters of two bytes,
	// combining marks, tabs, breaks and a word that no line holds.
	for i, n := range []int{4000, 3, 1, 200, 3500} {
		style := small
		if i%2 == 1 {
			style = large
		}
		text := strings.Repeat("one tw\u00f6 thre\u0301e four ", n)
		p.Spans = append(p.Spans, Span{Text: text, Style: style, Start: i}, Span{Kind: TabSpan, Style: small},
			Span{Text: "end", Style: large})
		if i == 2 {
			p.Spans = append(p.Spans, Span{Kind: LineBreakSpan, Style: small}, Span{Text: strings.Repeat("x", 5000), Style: small})
		}
	}
	if !long(&p) {
		t.Fatal("the paragraph is not long")
	}
	whole, err := fonts.shapeWhole(p, newFontCache())
	if err != nil {
		t.Fatal(err)
	}
	parts, err := fonts.Shape(p)
	if err != nil {
		t.Fatal(err)
	}
	if parts.long == nil {
		t.Fatal("the paragraph was shaped whole")
	}
	// Positions of the two differ where a character has no position of its own.
	rune := func(at int) int {
		if at == len(whole.clusters) {
			return parts.Len()
		}
		return whole.clusters[at].a
	}
	for _, width := range []Length{300 * Point, 1000 * Point} {
		for _, beside := range []bool{false, true} {
			for a, b, line := 0, 0, 0; a < whole.Len(); line++ {
				var want, got Line
				if beside {
					want, _ = whole.LineBeside(a, width, 50*Point, width, 20*Point)
					got, _ = parts.LineBeside(b, width, 50*Point, width, 20*Point)
				} else {
					want, got = whole.Line(a, width), parts.Line(b, width)
				}
				if want.Next <= a {
					break
				}
				a, b = want.Next, got.Next
				if b != rune(a) {
					t.Fatalf("width %v line %d: next is %d, want %d", width, line, b, rune(a))
				}
				want.Next, got.Next = 0, 0
				if !reflect.DeepEqual(want, got) {
					t.Fatalf("width %v line %d:\n got %+v\nwant %+v", width, line, got, want)
				}
			}
		}
	}
	n1, _ := whole.Widths()
	if n2, _ := parts.Widths(); n1 != n2 {
		t.Errorf("narrowest is %v, want %v", n2, n1)
	}
}
