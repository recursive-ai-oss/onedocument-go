package presentation_test

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/presentation"
)

// Finding what a placeholder stands on does not read all of the layout again
// for each shape, and sees the layout as it is after a change.
func TestManyPlaceholders(t *testing.T) {
	const n = 500
	p := presentation.New()
	layout := p.Layout("Blank")
	var shapes strings.Builder
	for i := range n {
		fmt.Fprintf(&shapes, `<p:sp><p:nvSpPr><p:cNvPr id="%d" name="s"/><p:cNvSpPr/><p:nvPr><p:ph idx="%d"/></p:nvPr></p:nvSpPr>`+
			`<p:spPr><a:xfrm><a:off x="%d" y="0"/><a:ext cx="1" cy="1"/></a:xfrm></p:spPr></p:sp>`, i+2, i+1, i)
	}
	tree := layout.Node().FirstElement()
	for tree.LocalName() != "cSld" {
		tree = tree.NextElement()
	}
	tree = tree.FirstElement()
	if _, err := tree.AppendXML(shapes.String()); err != nil {
		t.Fatal(err)
	}
	slide, err := p.AddSlide(layout)
	if err != nil {
		t.Fatal(err)
	}
	var all []*presentation.Shape
	for s := range slide.Shapes() {
		all = append(all, s)
	}
	if len(all) != n {
		t.Fatalf("%d shapes", len(all))
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i, s := range all {
		if at, ok := s.Transform(); !ok || int(at.Offset.Value.X) != i {
			t.Fatalf("shape %d: %v %v", i, at, ok)
		}
	}
	runtime.ReadMemStats(&after)
	if grown := after.TotalAlloc - before.TotalAlloc; grown > 4<<20 {
		t.Errorf("%d MB allocated", grown>>20)
	}
	first := all[0].Parent()
	if err := first.Node().Remove(); err != nil {
		t.Fatal(err)
	}
	// The master's body now stands for the one taken off the layout.
	if at, _ := all[0].Transform(); all[0].Parent() == nil || all[0].Parent().Node() == first.Node() || at.Offset.Value.X == 0 {
		t.Errorf("a placeholder taken off the layout still places the shape: %v", at.Offset)
	}
}
