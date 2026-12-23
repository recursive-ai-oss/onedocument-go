package layout_test

import (
	"testing"

	"recursiveai.org/go/onedocument/layout"
)

func TestTabsPastTheWidth(t *testing.T) {
	for _, c := range []struct {
		kind   layout.TabKind
		within bool
		first  int // characters on the first line
	}{
		{layout.TabStart, false, 3},
		{layout.TabStart, true, 1},
		{layout.TabEnd, true, 3},
	} {
		s := shape(t, layout.Paragraph{Spans: []layout.Span{{Text: "a", Style: plain}, {Kind: layout.TabSpan, Style: plain}, {Text: "b", Style: plain}},
			Tabs: []layout.Tab{{Position: 300 * layout.Point, Kind: c.kind}}, TabsWithinWidth: c.within})
		l := s.Line(0, 200*layout.Point)
		if l.Next != c.first {
			t.Errorf("kind %v, within %v: the first line ends at %d, want %d", c.kind, c.within, l.Next, c.first)
		}
		if c.kind == layout.TabEnd && l.Runs[len(l.Runs)-1].X+l.Runs[len(l.Runs)-1].Width != 200*layout.Point {
			t.Errorf("the text ends at %v", (l.Runs[len(l.Runs)-1].X + l.Runs[len(l.Runs)-1].Width).Points())
		}
	}
}
