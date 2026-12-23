package main

import (
	"bytes"
	"errors"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// addChart puts a bar chart of the amount of each item into a paragraph, with
// the values at the ends of the bars and no value axis. The categories run
// downwards, in the order of the table. One point holds what the tags show
// until the template is filled.
func addChart(at document.Paragraph) error {
	none := drawing.Line{Fill: drawing.Fill{Kind: drawing.NoFill}}
	c, err := at.AddChart(chart.Spec{
		Type:       chart.Bar,
		Categories: chart.Texts("{{ l.item }}"),
		Series:     []chart.SeriesSpec{{Name: "Amount", Values: chart.Numbers(1)}},
		NoTitle:    true,
		Legend:     chart.LegendNone,
		GapWidth:   drawing.Set(60),
		Labels:     &chart.Labels{FormatCode: "#,##0.00", Position: "outEnd"},
		XAxis: chart.AxisSpec{Reverse: drawing.Set(true), Format: &chart.Format{HasLine: true,
			Line: drawing.Line{Width: drawing.Set(drawing.EMU(9525)), Fill: drawing.Solid(drawing.SRGB(drawing.RGB{R: 0xD5, G: 0xDB, B: 0xD7}))}}},
		YAxis:       chart.AxisSpec{Min: drawing.Set(0.0), Hidden: drawing.Set(true), MajorGridlines: drawing.Set(false)},
		Area:        &chart.Format{Fill: drawing.Fill{Kind: drawing.NoFill}, Line: none, HasLine: true},
		Text:        &chart.TextFormat{Color: drawing.ThemeColorRef("tx2")},
		Width:       6120000, // 17 cm
		Height:      2016000, // 5.6 cm
		Description: "A bar chart of the amount of each item",
	})
	if err != nil {
		return err
	}
	// The workbook behind the chart, which "Edit data" opens, gets the tags of
	// the loop: the series follow the rows they make.
	rels, err := c.Part().Relationships()
	if err != nil {
		return err
	}
	for rel := range rels.All() {
		if book := rels.Part(rel); book != nil {
			data, err := book.Data()
			if err != nil {
				return err
			}
			filled, err := tags(data)
			if err != nil {
				return err
			}
			book.SetData(filled)
			return nil
		}
	}
	return errors.New("the chart has no workbook")
}

func tags(data []byte) ([]byte, error) {
	wb, err := spreadsheet.OpenBytes(data)
	if err != nil {
		return nil, err
	}
	sheet := wb.SheetAt(0)
	for _, cell := range [][2]string{{"A2", "{% for l in lines %}{{ l.item }}"}, {"B2", "{{ l.quantity * l.price }}{% endfor %}"}} {
		if err := sheet.Cell(cell[0]).SetString(cell[1]); err != nil {
			return nil, err
		}
	}
	var out bytes.Buffer
	_, err = wb.WriteTo(&out)
	return out.Bytes(), err
}
