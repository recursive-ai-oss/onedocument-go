package sheets_test

import (
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/sheets"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// The icons of an icon set are drawn, and a data bar fades towards its end.
func TestIconsAndBars(t *testing.T) {
	fonts := layout.NewFonts()
	if err := fonts.Add(testFont("Calibri")); err != nil {
		t.Fatal(err)
	}
	w := spreadsheet.New()
	s := w.Sheet("Sheet1")
	for i, ref := range []string{"A1", "A2", "A3"} {
		s.Cell(ref).SetNumber(float64(i + 1))
	}
	values, err := spreadsheet.ParseRange("A1:A3")
	if err != nil {
		t.Fatal(err)
	}
	point := func(kind, value string) spreadsheet.Threshold {
		return spreadsheet.Threshold{Type: kind, Value: value}
	}
	err = s.AddConditionalFormat([]spreadsheet.Range{values},
		spreadsheet.ConditionalRule{Type: "iconSet", IconSet: &spreadsheet.IconSet{Name: "3TrafficLights1",
			Points: []spreadsheet.Threshold{point("percent", "0"), point("percent", "33"), point("percent", "67")}}},
		spreadsheet.ConditionalRule{Type: "dataBar", DataBar: &spreadsheet.DataBar{Min: point("min", ""), Max: point("max", "")}})
	if err != nil {
		t.Fatal(err)
	}
	painted, err := sheets.Paint(w, render.WithFonts(fonts))
	if err != nil {
		t.Fatal(err)
	}
	var svg strings.Builder
	if err := painted.WriteSVG(&svg, 0, render.SVGOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"#D9443F", "#EDB120", "#3E9B57", "Gradient"} {
		if !strings.Contains(svg.String(), want) {
			t.Errorf("%s is not painted", want)
		}
	}
}
