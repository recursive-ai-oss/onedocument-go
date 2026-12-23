package spreadsheet_test

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func chartData(t *testing.T) (*spreadsheet.Workbook, *spreadsheet.Sheet) {
	t.Helper()
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	if err := s.SetName("Q1 data"); err != nil {
		t.Fatal(err)
	}
	for i, row := range [][3]any{{"Region", "Units", "Rate"}, {"North", 12.0, 0.5}, {"South", nil, 0.7}, {"East", 15.0, 0.6}} {
		for j, v := range row {
			var err error
			switch v := v.(type) {
			case string:
				err = s.CellAt(i+1, j+1).SetString(v)
			case float64:
				err = s.CellAt(i+1, j+1).SetNumber(v)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	return wb, s
}

func chartBytes(t *testing.T, wb *spreadsheet.Workbook) []byte {
	t.Helper()
	var b bytes.Buffer
	if _, err := wb.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func columnSpec() chart.Spec {
	return chart.Spec{TitleRef: "A1", Categories: chart.Ref("A2:A4"),
		Series: []chart.SeriesSpec{{NameRef: "B1", Values: chart.Ref("B2:B4")}}}
}

func TestAddChart(t *testing.T) {
	wb, s := chartData(t)
	spec := columnSpec()
	made, err := s.AddChart(spreadsheet.Ref{Row: 2, Column: 5}, spec)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Series[0].Values.Ref != "B2:B4" || spec.Series[0].Name != "" {
		t.Error("the caller's Spec was changed")
	}
	if made.Name() != "Chart 1" || made.Sheet() != s {
		t.Error(made.Name())
	}
	if err := wb.DefineName(spreadsheet.DefinedName{Name: "Rates", Formula: "'Q1 data'!$C$2:$C$4"}); err != nil {
		t.Fatal(err)
	}
	if _, err := wb.AddChartSheet("Rates chart", chart.Spec{Type: chart.Line, Series: []chart.SeriesSpec{{Values: chart.Ref("Rates")}}}); err != nil {
		t.Fatal(err)
	}
	again, err := spreadsheet.OpenBytes(chartBytes(t, wb))
	if err != nil {
		t.Fatal(err)
	}
	charts, err := again.Sheet("Q1 data").Charts()
	if err != nil || len(charts) != 1 {
		t.Fatal(charts, err)
	}
	c, err := charts[0].Read()
	if err != nil {
		t.Fatal(err)
	}
	ser := c.Groups[0].Series[0]
	if c.Title.Text != "Region" || c.Title.Ref != "'Q1 data'!$A$1" || ser.Name != "Units" || ser.NameRef != "'Q1 data'!$B$1" ||
		ser.Values.Ref != "'Q1 data'!$B$2:$B$4" || ser.Categories.Texts[2] != "East" || ser.Values.Numbers[0] != 12 || !math.IsNaN(ser.Values.Numbers[1]) {
		t.Errorf("%+v %+v %+v", c.Title, ser, ser.Values)
	}
	sheet := again.Sheet("Rates chart")
	if sheet.Kind() != spreadsheet.ChartSheet {
		t.Fatal(sheet.Kind())
	}
	charts, err = sheet.Charts()
	if err != nil || len(charts) != 1 {
		t.Fatal(charts, err)
	}
	if c, err = charts[0].Read(); err != nil || c.Groups[0].Series[0].Values.Ref != "'Q1 data'!$C$2:$C$4" || c.Groups[0].Series[0].Values.Numbers[1] != 0.7 {
		t.Errorf("a name: %+v %v", c.Groups[0].Series[0].Values, err)
	}
	// The references follow the sheet.
	if err := again.Sheet("Q1 data").SetName("Data"); err != nil {
		t.Fatal(err)
	}
	if c, _ = charts[0].Read(); c.Groups[0].Series[0].Values.Ref != "Data!$C$2:$C$4" {
		t.Error(c.Groups[0].Series[0].Values.Ref)
	}
}

func TestAddChartRefuses(t *testing.T) {
	wb, s := chartData(t)
	before := chartBytes(t, wb)
	for _, ref := range []string{"Nowhere!A1", "A2:B4", "SUM(A1)", "no such name"} {
		_, err := s.AddChart(spreadsheet.Ref{Row: 1, Column: 5}, chart.Spec{Series: []chart.SeriesSpec{{Values: chart.Ref(ref)}}})
		if !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("%s: %v", ref, err)
		}
	}
	if _, err := wb.AddChartSheet("c", chart.Spec{Series: []chart.SeriesSpec{{Values: chart.Ref("B2:B4")}}}); err == nil {
		t.Error("a chart sheet has no cells for a reference without a sheet")
	}
	if !bytes.Equal(before, chartBytes(t, wb)) {
		t.Error("a refused chart changed the workbook")
	}
}

func TestEditAndRemoveChart(t *testing.T) {
	wb, s := chartData(t)
	if _, err := s.AddChart(spreadsheet.Ref{Row: 2, Column: 5}, columnSpec()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddChart(spreadsheet.Ref{Row: 20, Column: 5}, columnSpec()); err != nil {
		t.Fatal(err)
	}
	wb, err := spreadsheet.OpenBytes(chartBytes(t, wb))
	if err != nil {
		t.Fatal(err)
	}
	s = wb.Sheet("Q1 data")
	charts, err := s.Charts()
	if err != nil || len(charts) != 2 || charts[1].Name() != "Chart 2" {
		t.Fatal(charts, err)
	}
	other, _ := charts[1].Part().Data()
	other = bytes.Clone(other)
	if err := charts[0].Edit(func(e *chart.Editor) error {
		if err := e.AddSeries(chart.SeriesSpec{NameRef: "C1", Values: chart.Ref("C2:C4"), Type: chart.Line, Secondary: true}); err != nil {
			return err
		}
		return e.SetSeries(0, chart.SeriesSpec{Values: chart.Ref("B2:B3"), Color: drawing.ThemeColorRef("accent3")})
	}); err != nil {
		t.Fatal(err)
	}
	c, err := charts[0].Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Groups) != 2 || c.Groups[0].Series[0].Values.Ref != "'Q1 data'!$B$2:$B$3" || c.Groups[1].Series[0].Name != "Rate" ||
		c.Groups[1].Series[0].Values.Numbers[2] != 0.6 {
		t.Errorf("%+v %+v", c.Groups[0].Series[0].Values, c.Groups[1].Series[0])
	}
	if now, _ := charts[1].Part().Data(); !bytes.Equal(now, other) {
		t.Error("the other chart changed")
	}
	// A failing edit leaves the chart.
	before, _ := charts[0].Part().Data()
	err = charts[0].Edit(func(e *chart.Editor) error {
		if err := e.SetTitle("x"); err != nil {
			return err
		}
		return e.SetSeries(0, chart.SeriesSpec{Values: chart.Ref("Nowhere!A1")})
	})
	if after, _ := charts[0].Part().Data(); err == nil || !bytes.Equal(before, after) {
		t.Error("a failed edit was kept", err)
	}
	if err := charts[0].Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := charts[0].Read(); err == nil {
		t.Error("a removed chart reads")
	}
	if list, _ := s.Charts(); len(list) != 1 {
		t.Fatal(len(list))
	}
	if err := charts[1].Remove(); err != nil {
		t.Fatal(err)
	}
	for p := range wb.Package().Parts() {
		if strings.Contains(p.Name(), "chart") || strings.Contains(p.Name(), "drawing") {
			t.Error("left behind:", p.Name())
		}
	}
	wb, err = spreadsheet.OpenBytes(chartBytes(t, wb))
	if err != nil {
		t.Fatal(err)
	}
	if list, err := wb.Sheet("Q1 data").Charts(); err != nil || len(list) != 0 {
		t.Error(list, err)
	}
}

func TestRemoveChartSheetChart(t *testing.T) {
	wb, _ := chartData(t)
	c, err := wb.AddChartSheet("c", chart.Spec{Series: []chart.SeriesSpec{{Values: chart.Numbers(1)}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Remove(); err != nil {
		t.Fatal(err)
	}
	if wb.Sheet("c") != nil {
		t.Error("the chart sheet stayed")
	}
	for p := range wb.Package().Parts() {
		if strings.Contains(p.Name(), "chart") || strings.Contains(p.Name(), "drawing") {
			t.Error("left behind:", p.Name())
		}
	}
}

func ExampleSheet_AddChart() {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	s.Cell("A1").SetString("North")
	s.Cell("A2").SetString("South")
	s.Cell("B1").SetNumber(12)
	s.Cell("B2").SetNumber(7)
	c, err := s.AddChart(s.Cell("D2").Ref(), chart.Spec{
		Title:      "Sales",
		Categories: chart.Ref("A1:A2"),
		Series:     []chart.SeriesSpec{{Name: "Units", Values: chart.Ref("B1:B2")}},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	read, err := c.Read()
	if err != nil {
		fmt.Println(err)
		return
	}
	values := read.Groups[0].Series[0].Values
	fmt.Println(c.Name(), values.Ref, values.Numbers)
	// Output: Chart 1 Sheet1!$B$1:$B$2 [12 7]
}

func ExampleWorkbook_AddChartSheet() {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	for i, v := range []float64{3, 5, 4} {
		s.CellAt(i+1, 1).SetNumber(v)
	}
	_, err := wb.AddChartSheet("Trend", chart.Spec{Type: chart.Line,
		Series: []chart.SeriesSpec{{Values: chart.Ref("Sheet1!A1:A3"), Trendlines: []*chart.Trendline{{Type: "linear"}}}}})
	if err != nil {
		fmt.Println(err)
		return
	}
	for sheet := range wb.Sheets() {
		fmt.Println(sheet.Name())
	}
	// Output:
	// Sheet1
	// Trend
}

func ExampleChart_Edit() {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	for i, v := range []float64{3, 5, 4} {
		s.CellAt(i+1, 1).SetNumber(v)
	}
	c, err := s.AddChart(s.Cell("C1").Ref(), chart.Spec{Series: []chart.SeriesSpec{{Values: chart.Ref("A1:A2")}}})
	if err != nil {
		fmt.Println(err)
		return
	}
	err = c.Edit(func(e *chart.Editor) error {
		if err := e.SetTitle("Orders"); err != nil {
			return err
		}
		// One row more.
		return e.SetSeries(0, chart.SeriesSpec{Values: chart.Ref("A1:A3")})
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	read, err := c.Read()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(read.Title.Text, read.Groups[0].Series[0].Values.Numbers)
	if err := c.Remove(); err != nil {
		fmt.Println(err)
	}
	// Output: Orders [3 5 4]
}

func TestFailedChartEditChangesNothing(t *testing.T) {
	wb, s := chartData(t)
	c, err := s.AddChart(spreadsheet.Ref{Row: 2, Column: 5}, columnSpec())
	if err != nil {
		t.Fatal(err)
	}
	before := chartBytes(t, wb)
	err = c.Edit(func(e *chart.Editor) error {
		if err := e.SetTitle("changed"); err != nil {
			return err
		}
		_ = e.RemoveSeries(99)
		return nil
	})
	if !errors.Is(err, diag.ErrInvalid) || !bytes.Equal(before, chartBytes(t, wb)) {
		t.Errorf("an ignored failure was written: %v", err)
	}
}

func TestChartPlaceAndSize(t *testing.T) {
	wb, s := chartData(t)
	if _, err := s.AddChart(spreadsheet.Ref{Row: 2, Column: 5}, columnSpec()); err != nil {
		t.Fatal(err)
	}
	sheet, err := wb.AddChartSheet("Alone", chart.Spec{Series: []chart.SeriesSpec{{Values: chart.Ref("'Q1 data'!B2:B4")}}})
	if err != nil {
		t.Fatal(err)
	}
	all, err := wb.Charts()
	if err != nil || len(all) != 2 {
		t.Fatal(len(all), err)
	}
	c := all[0]
	if at, ok := c.At(); !ok || at != (spreadsheet.Ref{Row: 2, Column: 5}) {
		t.Error(at, ok)
	}
	if w, h := c.Size(); w != 4572000 || h != 2743200 {
		t.Error(w, h)
	}
	if err := c.SetSize(1234567, 7654321); err != nil {
		t.Fatal(err)
	}
	if w, h := c.Size(); w != 1234567 || h != 7654321 {
		t.Error(w, h)
	}
	if err := c.SetSize(0, 1); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
	if _, ok := sheet.At(); ok || sheet.SetSize(1, 1) == nil {
		t.Error("a chart sheet has no cell and no size")
	}
}
