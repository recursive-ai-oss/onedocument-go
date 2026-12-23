package chart_test

import (
	"testing"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
)

// FuzzEdit changes a chart and the workbook behind it, both as a file could
// hold them.
func FuzzEdit(f *testing.F) {
	for _, typ := range []chart.Type{chart.Column, chart.Pie, chart.Scatter, chart.Stock} {
		values := chart.SeriesSpec{Name: "s", Values: chart.Numbers(1, 2)}
		part, book, err := chart.MarshalEmbedded(chart.Spec{Type: typ, Title: "t", Categories: chart.Texts("a", "b"),
			Series: []chart.SeriesSpec{values, values, values}})
		if err != nil {
			f.Fatal(err)
		}
		f.Add(part, book)
	}
	lim := diag.Limits{}.WithDefaults()
	f.Fuzz(func(t *testing.T, part, book []byte) {
		if len(part)+len(book) > 1<<16 {
			return
		}
		opts := []chart.Option{chart.WithLimits(lim)}
		if len(book) > 0 {
			opts = append(opts, chart.WithWorkbook(book))
		}
		e, err := chart.Edit(part, opts...)
		if err != nil {
			return
		}
		three := chart.Numbers(1, 2, 3)
		// Errors are expected; a panic or a part that no longer parses is not.
		_ = e.SetTitle("new")
		_ = e.SetLegend(chart.LegendRight)
		_ = e.SetCategories(chart.Texts("x", "y", "z"))
		_ = e.SetSeries(0, chart.SeriesSpec{Name: "n", Values: three, Color: drawing.ThemeColorRef("accent2"), Points: []*chart.DataPoint{{}}})
		_ = e.AddSeries(chart.SeriesSpec{Name: "m", Values: three, Sizes: three})
		_ = e.AddSeries(chart.SeriesSpec{Values: three, Type: chart.Line, Secondary: true})
		_ = e.SetAxis(chart.YAxis, chart.AxisSpec{Title: drawing.Set("y"), Max: drawing.Set(9.0), CrossesAt: drawing.Set(1.0)})
		_ = e.ResetAxisScale(chart.XAxis)
		_ = e.SetType(chart.Bar, chart.Stacked)
		_ = e.RemoveSeries(0)
		_ = e.SetTitle("")
		if _, err := e.Workbook(); err != nil {
			return
		}
		if e.Changed() {
			if _, err := e.Read(); err != nil && len(e.Bytes()) < 1<<16 {
				t.Errorf("the changed part cannot be read: %v\n%s", err, e.Bytes())
			}
		}
	})
}
