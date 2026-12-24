package calc_test

import (
	"context"
	"math/rand/v2"
	"slices"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

// column is a sheet of a few columns. It keeps lookup indexes when kept is set,
// which lets conditions be read a block at a time.
type columns struct {
	cells map[calc.Cell]calc.Value
	kept  bool
	cache calc.LookupCache
	alone int // cells read one at a time
}

func (s *columns) Cell(c calc.Cell) calc.Value {
	s.alone++
	c.Sheet = ""
	return s.cells[c]
}

func (s *columns) Cells(a calc.Area, visit func(row, col int, v calc.Value) bool) {
	var at []calc.Cell
	for c := range s.cells {
		if c.Row >= a.Row1 && c.Row <= a.Row2 && c.Column >= a.Column1 && c.Column <= a.Column2 {
			at = append(at, c)
		}
	}
	slices.SortFunc(at, func(x, y calc.Cell) int { return (x.Row-y.Row)*100 + x.Column - y.Column })
	for _, c := range at {
		if !visit(c.Row, c.Column, s.cells[c]) {
			return
		}
	}
}

func (s *columns) LookupCache() *calc.LookupCache {
	if s.kept {
		return &s.cache
	}
	return nil
}

// Reading a condition in blocks gives what reading it cell by cell gives, and
// takes the same number of steps.
func TestConditionsReadInBlocks(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	cells := map[calc.Cell]calc.Value{}
	for row := 1; row <= 5000; row++ {
		for col := 1; col <= 3; col++ {
			// Columns have dense stretches, sparse ones and blanks.
			if (row/700)%col == 0 && rng.IntN(8) != 0 || rng.IntN(50) == 0 {
				v := calc.NumberValue(float64(rng.IntN(100)))
				if col == 2 && rng.IntN(2) == 0 {
					v = calc.TextValue([]string{"big", "small", ""}[rng.IntN(3)])
				}
				cells[calc.Cell{Row: row, Column: col}] = v
			}
		}
	}
	for _, text := range []string{
		`SUMIF(B1:B5000,"big",A1:A5000)`,
		`SUMIF(B3:B4000,"<>big",A7)`,
		`SUMIF(C1:C5000,">10")`,
		`AVERAGEIF(B:B,"small",A:A)`,
		`SUMIFS(A1:A5000,B1:B5000,"big",C1:C5000,">50")`,
		`COUNTIFS(A1:A5000,">10",B1:B5000,"big",C1:C5000,"<90")`,
		`MAXIFS(A1:A5000,A1:A5000,"<90",A1:A5000,">2")`,
		`SUMIF(B1048000:B1048576,"",A1:A600)`,
	} {
		f, err := calc.Parse(text)
		if err != nil {
			t.Fatal(err)
		}
		at := calc.Cell{Row: 1, Column: 9}
		one, blocks := &columns{cells: cells}, &columns{cells: cells, kept: true}
		want, err := calc.NewEvaluator(one).Eval(context.Background(), f, at)
		if err != nil {
			t.Fatal(err)
		}
		got, err := calc.NewEvaluator(blocks).Eval(context.Background(), f, at)
		if err != nil || got.String() != want.String() {
			t.Errorf("%s = %v, %v in blocks, %v cell by cell", text, got, err, want)
		}
		if one.alone > 2000 && blocks.alone >= one.alone {
			t.Errorf("%s read %d cells alone in blocks, %d cell by cell", text, blocks.alone, one.alone)
		}
		// The least bound on steps that lets the formula through is the same.
		least := func(kept bool) int {
			lo, hi := 1, 1<<20
			for lo < hi {
				mid := (lo + hi) / 2
				e := calc.NewEvaluator(&columns{cells: cells, kept: kept}, calc.WithMaxSteps(mid))
				if _, err := e.Eval(context.Background(), f, at); err != nil {
					lo = mid + 1
				} else {
					hi = mid
				}
			}
			return lo
		}
		if a, b := least(false), least(true); a != b {
			t.Errorf("%s takes %d steps cell by cell, %d in blocks", text, a, b)
		}
	}
}
