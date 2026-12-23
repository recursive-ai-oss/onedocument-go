package spreadsheet_test

import (
	"testing"

	"recursiveai.org/go/onedocument/spreadsheet"
)

// FuzzEffectiveFormats asks for the look of cells under rules with arbitrary
// formulas, thresholds and texts.
func FuzzEffectiveFormats(f *testing.F) {
	f.Add("cellIs", "between", "1", "A1*2", "percentile", "50", 3)
	f.Add("top10", "", "", "", "percent", "NaN", -1)
	f.Add("expression", "", "SUM($A:$A)>0", "", "formula", "1e308*10", 1<<30)
	f.Add("timePeriod", "", "", "", "num", "-Inf", 0)
	f.Fuzz(func(t *testing.T, kind, operator, one, two, at, value string, rank int) {
		w := spreadsheet.New()
		s, err := w.AddSheet("S")
		if err != nil {
			t.Fatal(err)
		}
		s.Cell("A1").SetNumber(-1e308)
		s.Cell("A2").SetNumber(1e308)
		s.Cell("A3").SetString(value)
		g := []spreadsheet.Range{{From: spreadsheet.Ref{Row: 1, Column: 1}, To: spreadsheet.Ref{Row: 4, Column: 1}}}
		p := spreadsheet.Threshold{Type: at, Value: value}
		// A rule the writer refuses is not one to look at.
		_ = s.AddConditionalFormat(g, spreadsheet.ConditionalRule{Type: kind, Operator: operator,
			Formulas: []string{one, two}, Text: one, TimePeriod: operator, Rank: rank, StdDev: rank, Percent: rank%2 == 0})
		_ = s.AddConditionalFormat(g,
			spreadsheet.ConditionalRule{Type: "colorScale", ColorScale: []spreadsheet.ScaleStop{{At: p, Color: spreadsheet.RGB(0)},
				{At: spreadsheet.Threshold{Type: "max"}, Color: spreadsheet.RGB(0xFFFFFF)}}},
			spreadsheet.ConditionalRule{Type: "dataBar", DataBar: &spreadsheet.DataBar{Min: p, Max: spreadsheet.Threshold{Type: "max"}}},
			spreadsheet.ConditionalRule{Type: "iconSet", IconSet: &spreadsheet.IconSet{Name: kind, Points: []spreadsheet.Threshold{p, p, p}}})
		formats := s.EffectiveFormats()
		for row := 1; row <= 4; row++ {
			if b := formats.At(spreadsheet.Ref{Row: row, Column: 1}).DataBar; b != nil && !(b.Start >= -1e-9 && b.End <= 1+1e-9) {
				t.Errorf("bar %v to %v", b.Start, b.End)
			}
		}
	})
}
