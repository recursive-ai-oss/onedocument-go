package spreadsheet_test

import (
	"fmt"
	"math"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/spreadsheet"
)

func sheetOf(t *testing.T, values ...any) (*spreadsheet.Workbook, *spreadsheet.Sheet) {
	t.Helper()
	w := spreadsheet.New()
	s, err := w.AddSheet("S")
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range values {
		c := s.CellAt(i+1, 1)
		switch v := v.(type) {
		case int:
			err = c.SetNumber(float64(v))
		case string:
			err = c.SetString(v)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return w, s
}

var red = spreadsheet.Fill{Pattern: "solid", Foreground: spreadsheet.RGB(0xFF0000)}

func redStyle() *spreadsheet.DifferentialStyle {
	f := red
	return &spreadsheet.DifferentialStyle{Fill: &f}
}

// marked lists the rows of column A, up to n, that are filled red.
func marked(f *spreadsheet.EffectiveFormats, n int) (out []int) {
	for row := 1; row <= n; row++ {
		if f.At(spreadsheet.Ref{Row: row, Column: 1}).Style.Fill.Foreground == red.Foreground {
			out = append(out, row)
		}
	}
	return out
}

func rangeOf(t *testing.T, s string) []spreadsheet.Range {
	t.Helper()
	g, err := spreadsheet.ParseRange(s)
	if err != nil {
		t.Fatal(err)
	}
	return []spreadsheet.Range{g}
}

func TestConditionalRules(t *testing.T) {
	today := time.Date(2024, 3, 13, 12, 0, 0, 0, time.UTC) // Wednesday, serial 45364
	values := []any{10, 20, 30, 40, 20, "apple", "", 45364}
	for _, test := range []struct {
		rule spreadsheet.ConditionalRule
		want string
	}{
		{spreadsheet.ConditionalRule{Type: "cellIs", Operator: "between", Formulas: []string{"30", "20"}}, "[2 3 5]"},
		{spreadsheet.ConditionalRule{Type: "cellIs", Operator: "equal", Formulas: []string{"$A$2"}}, "[2 5]"},
		{spreadsheet.ConditionalRule{Type: "expression", Formulas: []string{"A2>A1"}}, "[1 2 3 5]"},
		{spreadsheet.ConditionalRule{Type: "containsText", Text: "PP"}, "[6]"},
		{spreadsheet.ConditionalRule{Type: "containsBlanks"}, "[7]"},
		{spreadsheet.ConditionalRule{Type: "duplicateValues"}, "[2 5]"},
		{spreadsheet.ConditionalRule{Type: "uniqueValues"}, "[1 3 4 6 8]"},
		{spreadsheet.ConditionalRule{Type: "top10", Rank: 2}, "[4 8]"},
		{spreadsheet.ConditionalRule{Type: "top10", Rank: 40, Percent: true, Bottom: true}, "[1 2 5]"},
		{spreadsheet.ConditionalRule{Type: "aboveAverage"}, "[8]"},
		{spreadsheet.ConditionalRule{Type: "aboveAverage", Below: true}, "[1 2 3 4 5]"},
		{spreadsheet.ConditionalRule{Type: "timePeriod", TimePeriod: "today"}, "[8]"},
	} {
		_, s := sheetOf(t, values...)
		test.rule.Style = redStyle()
		if err := s.AddConditionalFormat(rangeOf(t, "A1:A8"), test.rule); err != nil {
			t.Fatal(err)
		}
		f := s.EffectiveFormats(spreadsheet.WithToday(today))
		if got := fmt.Sprint(marked(f, 8)); got != test.want || f.Err() != nil {
			t.Errorf("%s %s: %s %v, want %s", test.rule.Type, test.rule.Operator, got, f.Err(), test.want)
		}
		if test.rule.Type == "timePeriod" && marked(s.EffectiveFormats(), 8) != nil {
			t.Error("a date rule applied without a date")
		}
	}
}

func TestConditionalPriority(t *testing.T) {
	_, s := sheetOf(t, 1, 5)
	bold := &spreadsheet.DifferentialStyle{Font: &spreadsheet.Font{Bold: true}}
	green := &spreadsheet.DifferentialStyle{Fill: &spreadsheet.Fill{Pattern: "solid", Foreground: spreadsheet.RGB(0x00FF00)}}
	err := s.AddConditionalFormat(rangeOf(t, "A1:A2"),
		spreadsheet.ConditionalRule{Type: "cellIs", Operator: "greaterThan", Formulas: []string{"3"}, Priority: 1, StopIfTrue: true, Style: redStyle()},
		spreadsheet.ConditionalRule{Type: "expression", Formulas: []string{"TRUE"}, Priority: 2, Style: bold},
		spreadsheet.ConditionalRule{Type: "expression", Formulas: []string{"TRUE"}, Priority: 3, Style: green})
	if err != nil {
		t.Fatal(err)
	}
	f := s.EffectiveFormats()
	one, two := f.At(spreadsheet.Ref{Row: 1, Column: 1}).Style, f.At(spreadsheet.Ref{Row: 2, Column: 1}).Style
	if !one.Font.Bold || one.Fill.Foreground != spreadsheet.RGB(0x00FF00) {
		t.Errorf("rules that do not conflict: %+v", one)
	}
	if two.Font.Bold || two.Fill.Foreground != red.Foreground {
		t.Errorf("stopIfTrue: %+v", two)
	}
}

func TestScalesBarsAndIcons(t *testing.T) {
	w, s := sheetOf(t, 0, 50, 100, "x")
	err := s.AddConditionalFormat(rangeOf(t, "A1:A4"),
		spreadsheet.ConditionalRule{Type: "colorScale", ColorScale: []spreadsheet.ScaleStop{
			{At: spreadsheet.Threshold{Type: "min"}, Color: spreadsheet.RGB(0x000000)},
			{At: spreadsheet.Threshold{Type: "max"}, Color: spreadsheet.RGB(0xC86400)}}},
		spreadsheet.ConditionalRule{Type: "dataBar", DataBar: &spreadsheet.DataBar{Min: spreadsheet.Threshold{Type: "min"},
			Max: spreadsheet.Threshold{Type: "max"}, Color: spreadsheet.RGB(0x638EC6), HideValue: true}},
		spreadsheet.ConditionalRule{Type: "iconSet", IconSet: &spreadsheet.IconSet{Name: "3Arrows", Points: []spreadsheet.Threshold{
			{Type: "percent", Value: "0"}, {Type: "percent", Value: "50"}, {Type: "num", Value: "100", Exclusive: true}}}})
	if err != nil {
		t.Fatal(err)
	}
	_ = w
	f := s.EffectiveFormats()
	for i, want := range []struct {
		color uint32
		end   float64
		icon  int
	}{{0x000000, 0.1, 0}, {0x643200, 0.5, 1}, {0xC86400, 0.9, 1}} {
		got := f.At(spreadsheet.Ref{Row: i + 1, Column: 1})
		if got.Style.Fill.Foreground != spreadsheet.RGB(want.color) || got.DataBar == nil || got.Icon == nil || !got.HideValue {
			t.Fatalf("row %d: %+v", i+1, got)
		}
		if math.Abs(got.DataBar.End-want.end) > 1e-9 || got.DataBar.Start != 0 || got.Icon.Index != want.icon {
			t.Errorf("row %d: bar %+v icon %+v", i+1, got.DataBar, got.Icon)
		}
	}
	if got := f.At(spreadsheet.Ref{Row: 4, Column: 1}); got.DataBar != nil || got.Icon != nil {
		t.Error("text has a bar or icon")
	}
}

func TestTableStyle(t *testing.T) {
	_, s := sheetOf(t, "Name", "a", "b", "c")
	s.Cell("B1").SetString("N")
	table, err := s.AddTable("T", rangeOf(t, "A1:B4")[0], spreadsheet.TableOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// The cell's own fill stays over the table's.
	if err := s.Cell("B2").SetStyle(spreadsheet.Style{Fill: red}); err != nil {
		t.Fatal(err)
	}
	f := s.EffectiveFormats()
	at := func(a string) spreadsheet.Style {
		ref, _ := spreadsheet.ParseRef(a)
		return f.At(ref).Style
	}
	// TableStyleMedium2.
	accent, light := spreadsheet.Theme(4, 0), spreadsheet.Theme(4, 0.79998168889431442)
	if h := at("A1"); h.Fill.Foreground != accent || !h.Font.Bold || h.Font.Color != spreadsheet.Theme(0, 0) {
		t.Errorf("header: %+v", h)
	}
	if at("A2").Fill.Foreground != light || at("A3").Fill.Pattern != "" || at("A4").Fill.Foreground != light {
		t.Errorf("stripes: %v %v", at("A2").Fill, at("A3").Fill)
	}
	if at("B2").Fill.Foreground != red.Foreground {
		t.Errorf("cell fill: %v", at("B2").Fill)
	}
	// The frame is outside, horizontal lines are inside, none are vertical.
	if a := at("A3"); a.Border.Left.Style != "thin" || a.Border.Right.Style != "" || a.Border.Top.Style != "thin" {
		t.Errorf("borders: %+v", a.Border)
	}
	if at("C3").Fill.Pattern != "" || f.Affects(spreadsheet.Ref{Row: 5, Column: 1}) {
		t.Error("the style reaches outside its table")
	}

	// Every built-in style can be named.
	for _, name := range spreadsheet.TableStyleNames() {
		if err := table.SetStyle(name); err != nil {
			t.Fatal(err)
		}
		if !s.EffectiveFormats().Affects(spreadsheet.Ref{Row: 1, Column: 1}) {
			t.Errorf("%s does not apply", name)
		}
	}
	if n := len(spreadsheet.TableStyleNames()); n != 60 {
		t.Errorf("%d built-in styles", n)
	}
}

func ExampleSheet_EffectiveFormats() {
	w := spreadsheet.New()
	s, _ := w.AddSheet("Sales")
	s.Cell("A1").SetNumber(1200)
	g, _ := spreadsheet.ParseRange("A1:A10")
	s.AddConditionalFormat([]spreadsheet.Range{g}, spreadsheet.ConditionalRule{
		Type: "cellIs", Operator: "greaterThan", Formulas: []string{"1000"},
		Style: &spreadsheet.DifferentialStyle{Font: &spreadsheet.Font{Bold: true}},
	})
	formats := s.EffectiveFormats()
	fmt.Println(formats.At(spreadsheet.Ref{Row: 1, Column: 1}).Style.Font.Bold)
	// Output: true
}

func TestPivotStyle(t *testing.T) {
	_, s := salesBook()
	if _, err := addSales(s); err != nil {
		t.Fatal(err)
	}
	// The body is A1:B4: a header row, two items and the grand total, in
	// PivotStyleLight16.
	f := s.EffectiveFormats()
	at := func(row int) spreadsheet.Style { return f.At(spreadsheet.Ref{Row: row, Column: 1}).Style }
	light := spreadsheet.Theme(4, 0.79998168889431442)
	for _, row := range []int{1, 4} {
		if st := at(row); !st.Font.Bold || st.Fill.Foreground != light {
			t.Errorf("row %d: %+v", row, st)
		}
	}
	if st := at(2); st.Font.Bold || st.Fill.Pattern != "" || f.Affects(spreadsheet.Ref{Row: 5, Column: 1}) {
		t.Errorf("an item: %+v", st)
	}
}
