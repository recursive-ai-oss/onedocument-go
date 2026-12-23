package sheets_test

import (
	"slices"
	"testing"

	"recursiveai.org/go/onedocument/layout"
)

// TestAnchorsInAlternateContent places the anchors that stand inside
// mc:AlternateContent (ECMA-376 Part 3): the first choice that is understood,
// else the fallback.
func TestAnchorsInAlternateContent(t *testing.T) {
	w, s := book(t)
	s.Cell("A1").SetString("a")
	one := func(row int) string { return between(marker("from", 0, 0, row), marker("to", 1, 0, row+1), "<sp/>") }
	alternate := func(requires, choice, fallback string) string {
		return `<mc:AlternateContent xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006">` +
			`<mc:Choice xmlns:n="` + requires + `" Requires="n">` + choice + `</mc:Choice>` + fallback + `</mc:AlternateContent>`
	}
	const office, strange = "http://schemas.microsoft.com/office/drawing/2010/main", "http://example.com/strange"
	drawn(t, w, s,
		alternate(office, one(1), `<mc:Fallback>`+one(2)+`</mc:Fallback>`)+
			alternate(strange, one(3), `<mc:Fallback>`+one(4)+`</mc:Fallback>`)+
			alternate(strange, one(5), "")+
			alternate(office, one(6), `<mc:Fallback/>`))
	var tops []layout.Length
	for _, b := range boxes(render(t, w).Pages[0]) {
		tops = append(tops, b.Y-layout.Pt(54))
	}
	if want := []layout.Length{layout.Pt(15), layout.Pt(60), layout.Pt(90)}; !slices.Equal(tops, want) {
		t.Errorf("tops %v, want %v", tops, want)
	}
}
