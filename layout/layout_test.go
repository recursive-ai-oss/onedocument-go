package layout_test

import (
	"slices"
	"testing"

	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
)

func fonts(t testing.TB) *layout.Fonts {
	t.Helper()
	f := layout.NewFonts()
	if err := f.Add(testfont.Build("Test")); err != nil {
		t.Fatal(err)
	}
	return f
}

const pt = layout.Point

// Ten-point text in the test font: 5 points a character, 12 a line.
var plain = &layout.Style{Font: "Test"}

func shape(t testing.TB, p layout.Paragraph) *layout.Shaped {
	t.Helper()
	p.Mark = plain
	s, err := fonts(t).Shape(p)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func text(s string) []layout.Span { return []layout.Span{{Text: s, Style: plain}} }

func all(s *layout.Shaped, width layout.Length) []layout.Line {
	var out []layout.Line
	for at := 0; ; {
		l := s.Line(at, width)
		out = append(out, l)
		if l.Last {
			return out
		}
		at = l.Next
	}
}

func texts(lines []layout.Line) []string {
	var out []string
	for _, l := range lines {
		out = append(out, l.Text)
	}
	return out
}

func TestBreaking(t *testing.T) {
	for _, c := range []struct {
		in    string
		width layout.Length
		want  []string
	}{
		{"aaa bbb ccc", 40 * pt, []string{"aaa bbb", "ccc"}},
		{"abcdefghij", 20 * pt, []string{"abcd", "efgh", "ij"}},
		{"aa\u00adbb", 15 * pt, []string{"aa-", "bb"}},
		// The hyphen itself has to fit.
		{"a aa\u00adbb", 20 * pt, []string{"a", "aabb"}},
		{"ab\u2011cd ef", 30 * pt, []string{"ab-cd", "ef"}},
		// Width smaller than a character still moves on.
		{"ab", 0, []string{"a", "b"}},
		{"", 0, []string{""}},
	} {
		if got := texts(all(shape(t, layout.Paragraph{Spans: text(c.in)}), c.width)); !slices.Equal(got, c.want) {
			t.Errorf("%q at %v: %q, want %q", c.in, c.width.Points(), got, c.want)
		}
	}
}

// A line can be broken again at another width, as beside a floating object.
func TestWidthPerLine(t *testing.T) {
	s := shape(t, layout.Paragraph{Spans: text("aa bb cc dd")})
	first := s.Line(0, 10*pt)
	rest := s.Line(first.Next, 100*pt)
	if first.Text != "aa" || rest.Text != "bb cc dd" || !rest.Last {
		t.Fatalf("%q then %q", first.Text, rest.Text)
	}
}

func TestAlignment(t *testing.T) {
	spans := text("aa bb cc dd")
	j := all(shape(t, layout.Paragraph{Spans: spans, Align: layout.AlignJustify}), 50*pt)
	if j[0].Right != 50*pt || j[1].Right != 10*pt {
		t.Errorf("justified: %v, %v", j[0].Right.Points(), j[1].Right.Points())
	}
	r := all(shape(t, layout.Paragraph{Spans: text("\u05d0\u05d1 ab"), RightToLeft: true}), 100*pt)[0]
	if r.Right != 100*pt || r.Words[0].Right != 100*pt || r.Words[1].X >= r.Words[0].X {
		t.Errorf("right to left: %+v", r.Words)
	}
}

func TestTabs(t *testing.T) {
	p := layout.Paragraph{Spans: []layout.Span{{Text: "a"}, {Kind: layout.TabSpan}, {Text: "12.5"}, {Kind: layout.TabSpan}, {Text: "z"}},
		Tabs: []layout.Tab{{Position: 50 * pt, Kind: layout.TabDecimal}}}
	for i := range p.Spans {
		p.Spans[i].Style = plain
	}
	l := all(shape(t, p), 200*pt)[0]
	if got := []layout.Length{l.Words[1].X, l.Words[2].X}; !slices.Equal(got, []layout.Length{40 * pt, 72 * pt}) {
		t.Errorf("tabs at %v", got)
	}
}

func TestOfficeBrackets(t *testing.T) {
	for _, c := range []struct {
		in    string
		width layout.Length
		want  []string
	}{
		{"ab {{ cd", 30 * pt, []string{"ab {{", "cd"}},
		{"ab cd }}", 25 * pt, []string{"ab cd", "}}"}},
		{"ab c%}{%d", 30 * pt, []string{"ab", "c%}{%d"}},
	} {
		if got := texts(all(shape(t, layout.Paragraph{Spans: text(c.in), OfficeBrackets: true}), c.width)); !slices.Equal(got, c.want) {
			t.Errorf("%q at %v: %q, want %q", c.in, c.width.Points(), got, c.want)
		}
	}
}
