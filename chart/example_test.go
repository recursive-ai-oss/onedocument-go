package chart_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/layout"
)

func ExampleRead() {
	c, err := chart.Read(columns())
	if err != nil {
		panic(err)
	}
	s := c.Groups[0].Series[0]
	fmt.Println(c.Groups[0].Type, s.Name, s.Categories.Strings, s.Values.Numbers)
	// Output: column Series 0 [North South East West] [20 80 NaN 100]
}

func ExampleFind() {
	charts, err := chart.Find(testPackage(panics{}, columns()))
	if err != nil {
		panic(err)
	}
	for _, e := range charts {
		fmt.Println(e.Part.Name(), e.Description, e.Size.CX.Points(), e.Size.CY.Points())
	}
	// Output: /word/charts/chart10.xml Sales 400 300
}

func ExampleChart_Layout() {
	c, err := chart.Read(columns())
	if err != nil {
		panic(err)
	}
	// With chart.WithFonts, text is measured rather than estimated.
	d := c.Layout(400*layout.Point, 300*layout.Point)
	for _, item := range d.Items {
		if item.Fill != nil && item.Fill.Color.R == 0xff && item.Fill.Color.G == 0 {
			b := item.Path.Bounds()
			fmt.Printf("first column: %.0f %.0f %.0f %.0f\n", b.X, b.Y, b.Width, b.Height)
			break
		}
	}
	fmt.Println("plot area:", d.PlotArea)
	// Output:
	// first column: 64 222 32 48
	// plot area: {40 30 320 240}
}

func ExampleChart_Refresh() {
	c, err := chart.Read(columns())
	if err != nil {
		panic(err)
	}
	// A *spreadsheet.Workbook is a source too.
	n := c.Refresh(cells{"Data!$B$2:$B$5": {{1.0}, {2.0}, {3.0}, {4.0}}})
	fmt.Println(n, c.Groups[0].Series[0].Values.Numbers)
	// part.SetData(c.Bytes()) keeps the new caches.
	// Output: 1 [1 2 3 4]
}

func ExampleScaleAxis() {
	s := chart.ScaleAxis(nil, 3, 97, false)
	fmt.Println(s.Min, s.Max, s.MajorUnit, s.Ticks())
	// Output: 0 120 20 [0 20 40 60 80 100 120]
}

func ExampleLabelSkip() {
	// Twelve labels 30 points wide in slots of 20 show every second one.
	fmt.Println(chart.LabelSkip(12, 20, 30))
	// Output: 2
}

func ExampleChart_SetStyleParts() {
	c, err := chart.Read(columns())
	if err != nil {
		panic(err)
	}
	// The colour part of a file; Find reads it by itself.
	colors := `<cs:colorStyle xmlns:cs="http://schemas.microsoft.com/office/drawing/2012/chartStyle" ` +
		`xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" meth="cycle"><a:srgbClr val="00B050"/></cs:colorStyle>`
	if err := c.SetStyleParts(nil, []byte(colors)); err != nil {
		panic(err)
	}
	// The series has a fill of its own, which still wins.
	for _, item := range c.Layout(400*layout.Point, 300*layout.Point).Items {
		if item.Fill != nil && item.Fill.Color.R == 0xff && item.Fill.Color.G == 0 {
			fmt.Println("red")
			break
		}
	}
	// Output: red
}
