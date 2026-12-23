package presentation_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/presentation"
)

func blankSlide(p *presentation.Presentation) (*presentation.Slide, error) {
	return p.AddSlide(p.Layout("Blank"))
}

func TestChart(t *testing.T) {
	p := presentation.New()
	sl, err := blankSlide(p)
	if err != nil {
		t.Fatal(err)
	}
	box := presentation.Rect{X: 914400, Y: 914400, Width: 6096000, Height: 3657600}
	spec := chart.Spec{Categories: chart.Texts("a", "b"), Series: []chart.SeriesSpec{{Name: "s", Values: chart.Numbers(1, 2)}}}
	for range 2 {
		if _, err := sl.AddChart(spec, box); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if _, err := p.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	if p, err = presentation.OpenBytes(out.Bytes()); err != nil {
		t.Fatal(err)
	}
	for s := range p.Slides() {
		sl = s
	}
	charts, err := sl.Charts()
	if err != nil || len(charts) != 2 || charts[1].Shape().Name() != "Chart 2" {
		t.Fatal(charts, err)
	}
	if err := charts[0].Edit(func(e *chart.Editor) error {
		return e.SetType(chart.Line, "")
	}); err != nil {
		t.Fatal(err)
	}
	if c, err := charts[0].Read(); err != nil || c.Groups[0].Type != chart.Line {
		t.Fatal(err)
	}
	if err := charts[0].Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := charts[0].Read(); err == nil {
		t.Error("a removed chart reads")
	}
	var left []string
	for part := range p.Package().Parts() {
		if strings.Contains(part.Name(), "chart") || strings.Contains(part.Name(), "embedding") {
			left = append(left, part.Name())
		}
	}
	if len(left) != 2 {
		t.Error("the other chart and its workbook stay, no more:", left)
	}
}

func ExampleSlide_AddChart() {
	p := presentation.New()
	slide, err := p.AddSlide(p.Layout("Blank"))
	if err != nil {
		fmt.Println(err)
		return
	}
	// Columns, with a line against a second axis.
	c, err := slide.AddChart(chart.Spec{
		Categories: chart.Texts("North", "South"),
		Series: []chart.SeriesSpec{
			{Name: "Units", Values: chart.Numbers(12, 7)},
			{Name: "Margin", Values: chart.Numbers(0.31, 0.45), Type: chart.Line, Secondary: true},
		},
		SecondaryYAxis: chart.AxisSpec{FormatCode: drawing.Set("0%")},
	}, presentation.Rect{X: 914400, Y: 914400, Width: 7315200, Height: 4114800})
	if err != nil {
		fmt.Println(err)
		return
	}
	read, err := c.Read()
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, g := range read.Groups {
		fmt.Println(g.Type, g.Secondary, g.Series[0].Name)
	}
	// Output:
	// column false Units
	// line true Margin
}

func TestChartInAnEmptyBoxCanBeSeen(t *testing.T) {
	p := presentation.New()
	slide, err := p.AddSlide(p.Layout("Blank"))
	if err != nil {
		t.Fatal(err)
	}
	spec := chart.Spec{Series: []chart.SeriesSpec{{Values: chart.Numbers(1, 2)}}}
	if _, err := slide.AddChart(spec, presentation.Rect{}); err != nil {
		t.Fatal(err)
	}
	charts, err := p.Charts()
	if err != nil || len(charts) != 1 || charts[0].Name() != "Chart 1" {
		t.Fatal(len(charts), err)
	}
	if box, _ := charts[0].Shape().SlideBounds(); box.Width != 4572000 || box.Height != 2743200 {
		t.Errorf("%+v", box)
	}
}
