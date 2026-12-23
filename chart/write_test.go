package chart_test

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
)

func newSpec() chart.Spec {
	return chart.Spec{
		Title:      "Sales",
		Categories: chart.Texts("North", "South"),
		Series:     []chart.SeriesSpec{{Name: "2025", Values: chart.Numbers(12, 7)}, {Name: "2026", Values: chart.Numbers(14, math.NaN())}},
	}
}

func marshal(t *testing.T, s chart.Spec) *chart.Chart {
	t.Helper()
	data, err := chart.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	c, err := chart.Read(data)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func edit(t *testing.T, s chart.Spec) *chart.Editor {
	t.Helper()
	data, err := chart.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	// Markup the package does not know has to survive every edit.
	data = bytes.Replace(data, []byte("</c:ser>"),
		[]byte(`<c:extLst><c:ext uri="{keep}"><x:y xmlns:x="urn:x"/></c:ext></c:extLst></c:ser>`), 1)
	e, err := chart.Edit(data)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func reread(t *testing.T, e *chart.Editor) *chart.Chart {
	t.Helper()
	c, err := e.Read()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestMarshalDefaults(t *testing.T) {
	c := marshal(t, newSpec())
	g := c.Groups[0]
	if g.Type != chart.Column || g.Grouping != chart.Standard || g.GapWidth != 219 || g.Overlap != -27 {
		t.Errorf("group %+v", g)
	}
	if c.Title.Text != "Sales" || c.Legend == nil || c.Legend.Position != "bottom" || c.Blanks != chart.BlanksGap {
		t.Errorf("title, legend or blanks: %+v %+v %v", c.Title, c.Legend, c.Blanks)
	}
	s := g.Series[1]
	if s.Name != "2026" || s.Values.Numbers[0] != 14 || !math.IsNaN(s.Values.Numbers[1]) || s.Categories.Texts[1] != "South" {
		t.Errorf("series %+v %+v", s.Values, s.Categories)
	}
	if len(c.Axes) != 2 || c.Axes[0].Kind != "category" || c.Axes[0].MajorGridlines || !c.Axes[1].MajorGridlines {
		t.Errorf("axes %+v", c.Axes)
	}

	one := newSpec()
	one.Title, one.Series = "", one.Series[:1]
	c = marshal(t, one)
	if c.Legend != nil || c.Title == nil || c.AutoTitleDeleted {
		t.Errorf("one series shows its name and no legend: %+v %+v", c.Title, c.Legend)
	}
}

func TestMarshalEveryType(t *testing.T) {
	three := []chart.SeriesSpec{{Values: chart.Numbers(3, 4), Sizes: chart.Numbers(1, 2)}, {Values: chart.Numbers(1, 2), Sizes: chart.Numbers(1, 2)},
		{Values: chart.Numbers(2, 3), Sizes: chart.Numbers(1, 2)}}
	for _, typ := range []chart.Type{chart.Column, chart.Bar, chart.Line, chart.Area, chart.Pie, chart.Doughnut, chart.OfPie,
		chart.Scatter, chart.Bubble, chart.Radar, chart.Stock, chart.Surface} {
		c := marshal(t, chart.Spec{Type: typ, Series: three})
		if len(c.Groups) != 1 || c.Groups[0].Type != typ || len(c.Groups[0].Series) != 3 {
			t.Errorf("%s: %+v", typ, c.Groups)
		}
	}
	for _, typ := range []chart.Type{chart.Column, chart.Bar, chart.Line, chart.Area, chart.Pie, chart.Surface} {
		c := marshal(t, chart.Spec{Type: typ, ThreeD: true, Series: three})
		if !c.Groups[0].ThreeD || c.Groups[0].Type != typ {
			t.Errorf("3-D %s: %+v", typ, c.Groups[0])
		}
	}
}

func TestMarshalOptions(t *testing.T) {
	s := newSpec()
	s.Grouping = chart.PercentStacked
	s.Series[1].Type, s.Series[1].Secondary = chart.Line, true
	s.Series[0].Color = drawing.SRGB(drawing.RGB{R: 200})
	s.Series[0].Trendlines = []*chart.Trendline{{Type: "poly", Order: 3, ShowEquation: true}}
	s.Series[1].ErrorBars = []*chart.ErrorBars{{ValueType: "percentage", Value: 5}}
	s.Labels = &chart.Labels{FormatCode: "0.0"}
	s.YAxis = chart.AxisSpec{Title: drawing.Set("Units"), Min: drawing.Set(1.0), Max: drawing.Set(100.0), LogBase: drawing.Set(10.0), FormatCode: drawing.Set("0"),
		Reverse: drawing.Set(true), MajorGridlines: drawing.Set(false)}
	s.Legend, s.Blanks, s.DataTable = chart.LegendRight, chart.BlanksSpan, true
	c := marshal(t, s)
	if len(c.Groups) != 2 || !c.Groups[1].Secondary || c.Groups[1].Type != chart.Line || len(c.Axes) != 4 {
		t.Fatalf("combination: %+v, %d axes", c.Groups, len(c.Axes))
	}
	y := c.Axes[1]
	lo, _ := y.Min.Get()
	base, _ := y.LogBase.Get()
	if y.Title.Text != "Units" || lo != 1 || base != 10 || y.FormatCode != "0" || !y.Reverse || y.MajorGridlines {
		t.Errorf("value axis %+v", y)
	}
	first := c.Groups[0].Series[0]
	if len(first.Trendlines) != 1 || first.Trendlines[0].Order != 3 || first.Labels == nil || !first.Labels.Value ||
		first.Labels.FormatCode != "0.0" || first.Format.Fill.Color.XML() != drawing.SRGB(drawing.RGB{R: 200}).XML() {
		t.Errorf("series %+v %+v", first, first.Labels)
	}
	if len(c.Groups[1].Series[0].ErrorBars) != 1 || c.Legend.Position != "right" || c.Blanks != chart.BlanksSpan || !c.DataTable {
		t.Errorf("error bars, legend, blanks or table")
	}
}

func TestMarshalRefuses(t *testing.T) {
	v := chart.Numbers(1)
	one := []chart.SeriesSpec{{Values: v}}
	for name, s := range map[string]chart.Spec{
		"no series":     {},
		"256 series":    {Series: make([]chart.SeriesSpec, 256)},
		"texts":         {Series: []chart.SeriesSpec{{Values: chart.Texts("a")}}},
		"no values":     {Series: []chart.SeriesSpec{{}}},
		"no sizes":      {Type: chart.Bubble, Series: one},
		"two for stock": {Type: chart.Stock, Series: []chart.SeriesSpec{{Values: v}, {Values: v}}},
		"pie and line":  {Type: chart.Pie, Series: []chart.SeriesSpec{{Values: v}, {Values: v, Type: chart.Line}}},
		"3-D radar":     {Type: chart.Radar, ThreeD: true, Series: one},
		"position":      {Series: one, Labels: &chart.Labels{Position: `"/><x`}},
		"symbol":        {Series: []chart.SeriesSpec{{Values: v, Marker: &chart.Marker{Symbol: "<"}}}},
		"axis":          {Series: one, YAxis: chart.AxisSpec{Min: drawing.Set(2.0), Max: drawing.Set(1.0)}},
	} {
		if _, err := chart.Marshal(s); !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := chart.Marshal(chart.Spec{Type: chart.Treemap, Series: one}); !errors.Is(err, diag.ErrUnsupported) {
		t.Errorf("treemap: %v", err)
	}
	if _, _, err := chart.MarshalEmbedded(chart.Spec{Series: []chart.SeriesSpec{{Values: chart.Ref("A1:A2")}}}); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("a reference without a workbook: %v", err)
	}
}

func TestTextIsEscaped(t *testing.T) {
	bad := `"><c:v>&`
	c := marshal(t, chart.Spec{Title: bad, Categories: chart.Texts(bad), YAxis: chart.AxisSpec{Title: drawing.Set(bad), FormatCode: drawing.Set(bad)},
		Series: []chart.SeriesSpec{{Name: bad, Values: chart.Numbers(1)}}})
	s := c.Groups[0].Series[0]
	if c.Title.Text != bad || s.Name != bad || s.Categories.Texts[0] != bad || c.Axes[1].FormatCode != bad {
		t.Errorf("%q %q %q", c.Title.Text, s.Name, s.Categories.Texts[0])
	}
}

func TestStrict(t *testing.T) {
	data, err := chart.Marshal(newSpec(), chart.AsStrict())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`xmlns:c="http://purl.oclc.org/ooxml/drawingml/chart"`, `<c:gapWidth val="219%"`, `<a:lumMod val="65%"/>`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("no %s", want)
		}
	}
	e, err := chart.Edit(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.AddSeries(chart.SeriesSpec{Values: chart.Numbers(1, 2)}); err != nil {
		t.Fatal(err)
	}
	if out := string(e.Bytes()); strings.Contains(out, "schemas.openxmlformats.org") {
		t.Error("an edit of a Strict part wrote Transitional namespaces")
	}
}

func TestDates(t *testing.T) {
	d := chart.Dates(time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 2, 23, 0, 0, 0, time.UTC), time.Time{})
	if d.Numbers[0] != 1 || d.Numbers[1] != 46083 || !math.IsNaN(d.Numbers[2]) {
		t.Errorf("%v", d.Numbers)
	}
	c := marshal(t, chart.Spec{Categories: d, Series: []chart.SeriesSpec{{Values: chart.Numbers(1, 2, 3)}}})
	if c.Axes[0].Kind != "date" {
		t.Errorf("dates make a date axis, got %s", c.Axes[0].Kind)
	}
}

func TestEditKeepsTheRest(t *testing.T) {
	data, err := chart.Marshal(newSpec())
	if err != nil {
		t.Fatal(err)
	}
	e, err := chart.Edit(data)
	if err != nil {
		t.Fatal(err)
	}
	if e.Changed() || !bytes.Equal(e.Bytes(), data) {
		t.Fatal("opening changed the part")
	}
	if err := e.SetAxis(chart.YAxis, chart.AxisSpec{Max: drawing.Set(50.0)}); err != nil {
		t.Fatal(err)
	}
	want := bytes.Replace(data, []byte(`<c:orientation val="minMax"/></c:scaling><c:delete val="0"/><c:axPos val="l"/>`),
		[]byte(`<c:orientation val="minMax"/><c:max val="50"/></c:scaling><c:delete val="0"/><c:axPos val="l"/>`), 1)
	if !bytes.Equal(e.Bytes(), want) {
		t.Errorf("more than the maximum changed:\n%s", e.Bytes())
	}
}

func TestEdit(t *testing.T) {
	e := edit(t, newSpec())
	for _, err := range []error{
		e.SetTitle("Totals"),
		e.SetLegend(chart.LegendTop),
		e.SetSeries(0, chart.SeriesSpec{Name: "Old", Values: chart.Numbers(1, 2, 3), Color: drawing.ThemeColorRef("accent6"),
			Trendlines: []*chart.Trendline{{Type: "linear"}}}),
		e.SetCategories(chart.Texts("a", "b", "c")),
		e.AddSeries(chart.SeriesSpec{Name: "New", Values: chart.Numbers(4, 5, 6)}),
		e.AddSeries(chart.SeriesSpec{Name: "Rate", Values: chart.Numbers(7, 8, 9), Type: chart.Line, Secondary: true}),
		e.SetAxis(chart.SecondaryYAxis, chart.AxisSpec{Title: drawing.Set("Rate"), Min: drawing.Set(0.0)}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	c := reread(t, e)
	if c.Title.Text != "Totals" || c.Legend.Position != "top" || len(c.Groups) != 2 || len(c.Axes) != 4 || !c.Groups[1].Secondary {
		t.Fatalf("%q %v %d groups %d axes", c.Title.Text, c.Legend.Position, len(c.Groups), len(c.Axes))
	}
	s := c.Groups[0].Series
	if len(s) != 3 || s[0].Name != "Old" || len(s[0].Values.Numbers) != 3 || len(s[0].Trendlines) != 1 ||
		s[1].Categories.Texts[2] != "c" || s[2].Name != "New" || s[2].Categories.Texts[0] != "a" || s[2].Index != 2 {
		t.Errorf("series %+v %+v", s[0], s[2])
	}
	line := c.Groups[1].Series[0]
	if line.Name != "Rate" || line.Categories.Texts[1] != "b" || line.Index != 3 {
		t.Errorf("line %+v", line)
	}
	if !strings.Contains(string(e.Bytes()), `<c:ext uri="{keep}">`) {
		t.Error("an extension was lost")
	}
	// Removing the only line takes its axes with it.
	if err := e.RemoveSeries(3); err != nil {
		t.Fatal(err)
	}
	if c = reread(t, e); len(c.Groups) != 1 || len(c.Axes) != 2 {
		t.Errorf("%d groups, %d axes", len(c.Groups), len(c.Axes))
	}
	if err := e.SetTitle(""); err != nil {
		t.Fatal(err)
	}
	if c = reread(t, e); c.Title != nil || !c.AutoTitleDeleted {
		t.Error("the title stayed")
	}
}

func TestSetType(t *testing.T) {
	e := edit(t, newSpec())
	for _, typ := range []chart.Type{chart.Line, chart.Area, chart.Bar, chart.Radar, chart.Column} {
		if err := e.SetType(typ, ""); err != nil {
			t.Fatal(typ, err)
		}
		c := reread(t, e)
		s := c.Groups[0].Series[1]
		if c.Groups[0].Type != typ || len(c.Groups[0].Series) != 2 || s.Name != "2026" || s.Values.Numbers[0] != 14 {
			t.Fatalf("%s: %+v", typ, c.Groups[0])
		}
		if typ == chart.Line && (!s.Format.HasLine || s.Format.Line.Fill.Kind != drawing.SolidFill) {
			t.Errorf("a line series needs a line: %+v", s.Format)
		}
		if typ == chart.Column && s.Format.Fill.Kind != drawing.SolidFill {
			t.Errorf("a column series needs a fill: %+v", s.Format)
		}
		if want := map[bool]chart.AxisPosition{true: chart.AxisLeft, false: chart.AxisBottom}[typ == chart.Bar]; c.Axes[0].Position != want {
			t.Errorf("%s: category axis %s", typ, c.Axes[0].Position)
		}
	}
	if err := e.SetType("", chart.Stacked); err != nil {
		t.Fatal(err)
	}
	if c := reread(t, e); c.Groups[0].Grouping != chart.Stacked || c.Groups[0].Overlap != 100 {
		t.Errorf("%+v", c.Groups[0])
	}
	if err := e.SetType(chart.Pie, ""); !errors.Is(err, diag.ErrUnsupported) {
		t.Errorf("column into pie: %v", err)
	}
	pie := edit(t, chart.Spec{Type: chart.Pie, Series: newSpec().Series[:1]})
	if err := pie.SetType(chart.Doughnut, ""); err != nil {
		t.Fatal(err)
	}
	if c := reread(t, pie); c.Groups[0].Type != chart.Doughnut || c.Groups[0].HoleSize != 75 {
		t.Errorf("%+v", c.Groups[0])
	}
}

func TestEditRefusesAndChangesNothing(t *testing.T) {
	e := edit(t, newSpec())
	before := string(e.Bytes())
	for name, err := range map[string]error{
		"no such series": e.SetSeries(2, chart.SeriesSpec{Name: "x"}),
		"no axis":        e.SetAxis(chart.SecondaryYAxis, chart.AxisSpec{Title: drawing.Set("x")}),
		"legend":         e.SetLegend("middle"),
		"type":           e.AddSeries(chart.SeriesSpec{Values: chart.Numbers(1), Type: chart.Pie}),
		"crossed":        e.SetAxis(chart.YAxis, chart.AxisSpec{Min: drawing.Set(2.0), Max: drawing.Set(1.0)}),
	} {
		if err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if string(e.Bytes()) != before || e.Changed() {
		t.Error("a refused edit changed the part")
	}
}

func ExampleMarshal() {
	data, err := chart.Marshal(chart.Spec{
		Type:       chart.Bar,
		Title:      "Sales",
		Categories: chart.Texts("North", "South"),
		Series:     []chart.SeriesSpec{{Name: "2026", Values: chart.Numbers(12, 7)}},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	c, err := chart.Read(data)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(c.Groups[0].Type, c.Title.Text, c.Groups[0].Series[0].Values.Numbers)
	// Output: bar Sales [12 7]
}

func ExampleEdit() {
	data, err := chart.Marshal(chart.Spec{Series: []chart.SeriesSpec{{Name: "2026", Values: chart.Numbers(12, 7)}}})
	if err != nil {
		fmt.Println(err)
		return
	}
	e, err := chart.Edit(data)
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := e.SetType(chart.Line, ""); err != nil {
		fmt.Println(err)
		return
	}
	if err := e.SetAxis(chart.YAxis, chart.AxisSpec{Title: drawing.Set("Units"), Max: drawing.Set(20.0)}); err != nil {
		fmt.Println(err)
		return
	}
	c, err := e.Read()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(c.Groups[0].Type, c.Axes[1].Title.Text)
	// Output: line Units
}
