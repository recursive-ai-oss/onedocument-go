package chart_test

import (
	"testing"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
)

func TestLayoutNamesReplacedFonts(t *testing.T) {
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Test")); err != nil {
		t.Fatal(err)
	}
	// The part names no font, so its text is in Calibri, which the set lacks.
	c, err := chart.Read([]byte(`<c:chartSpace xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart">` +
		`<c:chart><c:plotArea><c:barChart><c:ser><c:idx val="0"/><c:order val="0"/><c:val><c:numLit><c:ptCount val="1"/>` +
		`<c:pt idx="0"><c:v>1</c:v></c:pt></c:numLit></c:val></c:ser><c:axId val="1"/><c:axId val="2"/></c:barChart>` +
		`<c:catAx><c:axId val="1"/><c:crossAx val="2"/></c:catAx><c:valAx><c:axId val="2"/><c:crossAx val="1"/></c:valAx>` +
		`</c:plotArea></c:chart></c:chartSpace>`))
	if err != nil {
		t.Fatal(err)
	}
	d := c.Layout(layout.Pt(300), layout.Pt(200), chart.WithFonts(fonts))
	if len(d.Substitutions) != 1 || d.Substitutions[0].Actual != "Test" {
		t.Errorf("substitutions: %v", d.Substitutions)
	}
}
