# Charts

One description, `chart.Spec`, makes a chart in a workbook, a Word document or
a presentation. A type, the categories and the series are enough; the zero value
of every other field is what Excel does, and the colours and fonts are those of
the file's theme.

## In a workbook

Series refer to cells. A reference without a sheet means the sheet the chart is
on. The values the cells hold are kept in the chart, so that it shows before any
calculation; call `Recalculate` first where formulas have no values yet.

```go
wb := spreadsheet.New()
s := wb.SheetAt(0)
for i, row := range []struct {
	region       string
	units, share float64
}{{"North", 12, 0.31}, {"South", 7, 0.45}, {"East", 15, 0.28}} {
	s.CellAt(i+2, 1).SetString(row.region)
	s.CellAt(i+2, 2).SetNumber(row.units)
	s.CellAt(i+2, 3).SetNumber(row.share)
}
s.Cell("B1").SetString("Units")
s.Cell("C1").SetString("Share")

// Columns, with a line against a second axis.
_, err := s.AddChart(s.Cell("E2").Ref(), chart.Spec{
	Title:      "Sales",
	Categories: chart.Ref("A2:A4"),
	Series: []chart.SeriesSpec{
		{NameRef: "B1", Values: chart.Ref("B2:B4")},
		{NameRef: "C1", Values: chart.Ref("C2:C4"), Type: chart.Line, Secondary: true},
	},
	SecondaryYAxis: chart.AxisSpec{NumberFormat: "0%"},
})
if err != nil {
	return err
}
// A chart on a sheet of its own.
_, err = wb.AddChartSheet("Units", chart.Spec{
	Type:       chart.Bar,
	Categories: chart.Ref("Sheet1!A2:A4"),
	Series:     []chart.SeriesSpec{{Values: chart.Ref("Sheet1!B2:B4")}},
	Labels:     &chart.Labels{},
})
if err != nil {
	return err
}
return wb.SaveFile("sales.xlsx")
```

## In a document or a presentation

The data is given as Go values. It is written into a workbook embedded beside
the chart, so that Word and PowerPoint can edit it.

```go
spec := chart.Spec{
	Type:       chart.Doughnut,
	Title:      "Where orders come from",
	Categories: chart.Texts("Online", "Shops", "Phone"),
	Series:     []chart.SeriesSpec{{Name: "Share", Values: chart.Numbers(60, 30, 10)}},
	Labels:     &chart.Labels{Percent: true},
}

doc := document.New()
body, err := doc.Body()
if err != nil {
	return err
}
paragraph, err := body.AddParagraph("")
if err != nil {
	return err
}
if _, err := paragraph.AddChart(spec); err != nil {
	return err
}

deck := presentation.New()
slide, err := deck.AddSlide(deck.Layout("Blank"))
if err != nil {
	return err
}
box := presentation.Rect{X: 914400, Y: 914400, Width: 7315200, Height: 4114800}
if _, err := slide.AddChart(spec, box); err != nil {
	return err
}
if err := doc.SaveFile("orders.docx"); err != nil {
	return err
}
return deck.SaveFile("orders.pptx")
```

## Changing a chart

`Charts` lists the charts of a sheet, a document or a slide. `Edit` changes one
where it stands: what an editor method does not name, styling and extension
lists among it, stays as it was. `Remove` takes a chart out with the parts only
it used.

```go
wb, err := spreadsheet.OpenFile("sales.xlsx")
if err != nil {
	return err
}
defer wb.Close()
charts, err := wb.SheetAt(0).Charts()
if err != nil {
	return err
}
err = charts[0].Edit(func(e *chart.Editor) error {
	if err := e.SetTitle("Sales, first half"); err != nil {
		return err
	}
	if err := e.SetSeries(0, chart.SeriesSpec{Color: drawing.ThemeColorRef("accent6")}); err != nil {
		return err
	}
	if err := e.RemoveSeries(1); err != nil {
		return err
	}
	return e.SetAxis(chart.YAxis, chart.AxisSpec{Title: "Units", Max: drawing.Set(20.0)})
})
if err != nil {
	return err
}
return wb.SaveFile("sales.xlsx")
```

The type of a chart changes between column, bar, line, area and radar, and
between pie and doughnut (`SetType`). In a document or a presentation, values
given to the editor are written into the embedded workbook too.

## What can be made

Column, bar, line, area, pie, pie of pie, doughnut, scatter, bubble, radar,
stock and surface charts, stacked and percent stacked, the 3-D forms of column,
bar, line, area, pie and surface, and combinations of column, line, area,
scatter and stock series on one or two pairs of axes.

- Extended charts (waterfall, histogram, Pareto, box and whisker, treemap,
  sunburst, funnel, map) are read and painted, but not made or edited. They can
  be removed.
- The categories of a series are one row or one column of cells; multi-level
  categories are not made.
- No chart style or colour style part is written: the formatting stands in the
  chart itself.
- A defined name given as a reference is replaced by the cells it stands for,
  so the chart does not follow later changes of the name.
- LibreOffice has no surface charts, and shows a stock chart on a date axis
  only when the axis chooses dates itself, which is what is written.
