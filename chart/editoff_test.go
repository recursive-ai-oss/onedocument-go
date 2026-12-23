package chart_test

import (
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
)

func TestAxisThingsTurnOffAgain(t *testing.T) {
	s := newSpec()
	s.XAxis = chart.AxisSpec{LabelSkip: drawing.Set(2)}
	s.YAxis = chart.AxisSpec{Title: drawing.Set("Units"), LogBase: drawing.Set(10.0), FormatCode: drawing.Set("0.00")}
	e := edit(t, s)
	c := reread(t, e)
	if x, y := c.Axes[0], c.Axes[1]; x.TickLabelSkip.Or(0) != 2 || y.Title == nil || y.LogBase.Or(0) != 10 || y.SourceLinked {
		t.Fatalf("not made: %+v %+v", x, y)
	}
	if err := e.SetAxis(chart.XAxis, chart.AxisSpec{LabelSkip: drawing.Set(0)}); err != nil {
		t.Fatal(err)
	}
	err := e.SetAxis(chart.YAxis, chart.AxisSpec{Title: drawing.Set(""), LogBase: drawing.Set(0.0), FormatCode: drawing.Set("")})
	if err != nil {
		t.Fatal(err)
	}
	c = reread(t, e)
	if x, y := c.Axes[0], c.Axes[1]; x.TickLabelSkip.IsSet() || y.Title != nil || y.LogBase.IsSet() || !y.SourceLinked || y.FormatCode != "General" {
		t.Errorf("not turned off: %+v %+v", x, y)
	}
}

func TestSeriesThingsTurnOffAgain(t *testing.T) {
	line := newSpec()
	line.Type = chart.Line
	line.Series[0].Smooth = drawing.Set(true)
	e := edit(t, line)
	if err := e.SetSeries(0, chart.SeriesSpec{Smooth: drawing.Set(false)}); err != nil {
		t.Fatal(err)
	}
	if reread(t, e).Groups[0].Series[0].Smooth {
		t.Error("still smooth")
	}

	columns := newSpec()
	columns.Series[0].InvertIfNegative = drawing.Set(true)
	columns.Series[0].Points = []*chart.DataPoint{{Index: 1, InvertIfNegative: true}}
	e = edit(t, columns)
	if err := e.SetSeries(0, chart.SeriesSpec{InvertIfNegative: drawing.Set(false)}); err != nil {
		t.Fatal(err)
	}
	if got := reread(t, e).Groups[0].Series[0]; got.InvertIfNegative || got.Points[0].InvertIfNegative {
		t.Error("still inverted")
	}

	pie := newSpec()
	pie.Type = chart.Pie
	pie.Series = pie.Series[:1]
	pie.Series[0].Explosion = drawing.Set(20)
	pie.Series[0].Points = []*chart.DataPoint{{Index: 0, Explosion: drawing.Set(30)}}
	e = edit(t, pie)
	if err := e.SetSeries(0, chart.SeriesSpec{Explosion: drawing.Set(0)}); err != nil {
		t.Fatal(err)
	}
	if got := reread(t, e).Groups[0].Series[0]; got.Explosion != 0 || got.Points[0].Explosion.Or(0) != 0 {
		t.Errorf("still exploded: %+v", got)
	}
	// The colour of the series replaces that of each slice.
	red := drawing.SRGB(drawing.RGB{R: 200})
	if err := e.SetSeries(0, chart.SeriesSpec{Color: red}); err != nil {
		t.Fatal(err)
	}
	for _, p := range reread(t, e).Groups[0].Series[0].Points {
		if p.Format != nil {
			t.Errorf("point %d keeps its own look", p.Index)
		}
	}
}

func TestResetSeriesFormat(t *testing.T) {
	for name, s := range map[string]chart.Spec{
		"column":        {},
		"line":          {Type: chart.Line, Markers: true},
		"scatter":       {Type: chart.Scatter},
		"scatter lines": {Type: chart.Scatter, Style: chart.StyleLine},
		"radar":         {Type: chart.Radar},
		"pie":           {Type: chart.Pie},
	} {
		s.Categories = chart.Numbers(1, 2, 3)
		s.Series = []chart.SeriesSpec{{Name: "a", Values: chart.Numbers(3, 1, 2)}}
		if s.Type != chart.Pie {
			s.Series = append(s.Series, chart.SeriesSpec{Name: "b", Values: chart.Numbers(1, 2, 3)})
		}
		plain, err := chart.Marshal(s)
		if err != nil {
			t.Fatal(name, err)
		}
		e, err := chart.Edit(plain)
		if err != nil {
			t.Fatal(name, err)
		}
		change := chart.SeriesSpec{Color: drawing.SRGB(drawing.RGB{R: 200})}
		if s.Type == chart.Line {
			change.Marker = &chart.Marker{Symbol: "square", Size: 9}
		}
		if err := e.SetSeries(0, change); err != nil {
			t.Fatal(name, err)
		}
		if string(e.Bytes()) == string(plain) {
			t.Fatal(name, "nothing changed")
		}
		if err := e.ResetSeriesFormat(0); err != nil {
			t.Fatal(name, err)
		}
		if got := string(e.Bytes()); got != string(plain) {
			t.Errorf("%s: not as made:\n%s\nwant\n%s", name, got, plain)
		}
	}
}

func TestEditorRefusesWhatItWouldDrop(t *testing.T) {
	e := edit(t, newSpec())
	before := string(e.Bytes())
	for name, f := range map[string]func() error{
		"smooth columns": func() error { return e.SetSeries(0, chart.SeriesSpec{Smooth: drawing.Set(true)}) },
		"marker":         func() error { return e.SetSeries(0, chart.SeriesSpec{Marker: &chart.Marker{}}) },
		"explosion":      func() error { return e.SetSeries(0, chart.SeriesSpec{Explosion: drawing.Set(5)}) },
		"x values":       func() error { return e.SetSeries(0, chart.SeriesSpec{XValues: chart.Numbers(1)}) },
		"sizes added":    func() error { return e.AddSeries(chart.SeriesSpec{Values: chart.Numbers(1), Sizes: chart.Numbers(1)}) },
		"minimum":        func() error { return e.SetAxis(chart.XAxis, chart.AxisSpec{Min: drawing.Set(1.0)}) },
		"log categories": func() error { return e.SetAxis(chart.XAxis, chart.AxisSpec{LogBase: drawing.Set(10.0)}) },
		"skip values":    func() error { return e.SetAxis(chart.YAxis, chart.AxisSpec{LabelSkip: drawing.Set(2)}) },
		"crosses twice": func() error {
			return e.SetAxis(chart.YAxis, chart.AxisSpec{Crosses: chart.CrossesMax, CrossesAt: drawing.Set(1.0)})
		},
		"color and format": func() error {
			return e.SetSeries(0, chart.SeriesSpec{Color: drawing.ThemeColorRef("accent2"), Format: &chart.Format{}})
		},
	} {
		if err := f(); !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := e.SetAxis(chart.XAxis, chart.AxisSpec{Date: true}); !errors.Is(err, diag.ErrUnsupported) {
		t.Errorf("date: %v", err)
	}
	if string(e.Bytes()) != before {
		t.Error("a refused edit changed the part")
	}
	if err := e.Err(); err == nil || !strings.Contains(err.Error(), "") {
		t.Error("the failure was forgotten")
	}
}
