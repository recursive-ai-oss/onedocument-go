package sheets_test

import (
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// TestCellFills paints patterns and gradients as vectors.
func TestCellFills(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	red, blue := spreadsheet.RGB(0xFF0000), spreadsheet.RGB(0x0000FF)
	stops := []spreadsheet.GradientStop{{Color: red}, {Position: 1, Color: blue}}
	for cell, fill := range map[string]spreadsheet.Fill{
		"A1": {Pattern: "gray125"},
		"A2": {Gradient: &spreadsheet.Gradient{Degree: -270, Stops: stops}},
		"A3": {Gradient: &spreadsheet.Gradient{Type: "path", Left: 0.5, Right: 0.5, Top: 0.5, Bottom: 0.5, Stops: stops}},
		"A4": {Pattern: `"><script>`, Foreground: red},
	} {
		if err := s.Cell(cell).SetStyle(spreadsheet.Style{Fill: fill}); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := paintSVG(t, w, render.SVGOptions{})
	// The gray's dots are black paths over white, not a picture; the middle of
	// a path gradient is where its first colour starts, so it is painted too.
	for _, want := range []string{"<linearGradient", `fill="#000000"`, `fill="#ff0000"`} {
		if !strings.Contains(strings.ToLower(got), strings.ToLower(want)) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	if strings.Contains(got, "<image") || strings.Contains(got, "script") {
		t.Errorf("painted %s", got)
	}
}

// TestManyPatternedCells bounds the rectangles of a page: what is past the
// bound is a repeated picture.
func TestManyPatternedCells(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	if err := s.Cell("A1").SetStyle(spreadsheet.Style{Fill: spreadsheet.Fill{Pattern: "darkGrid"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Merge(spreadsheet.Range{From: spreadsheet.Ref{Row: 1, Column: 1}, To: spreadsheet.Ref{Row: 40, Column: 9}}); err != nil {
		t.Fatal(err)
	}
	// 9 columns by 40 rows is some 5,600 tiles of up to 32 rectangles.
	if got, _ := paintSVG(t, w, render.SVGOptions{}); !strings.Contains(got, "<image") {
		t.Errorf("%d bytes of SVG and no picture", len(got))
	}
}
