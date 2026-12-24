package spreadsheet_test

import (
	"testing"

	"recursiveai.org/go/onedocument/spreadsheet"
)

// Two formulas over long ranges are computed side by side when there are
// processors for it, with the results one processor gives.
func TestRecalculateLongRangesSideBySide(t *testing.T) {
	for _, workers := range []int{1, 4} {
		wb := spreadsheet.New()
		s, err := wb.AddSheet("S")
		if err != nil {
			t.Fatal(err)
		}
		for row := 1; row <= 6000; row++ {
			s.CellAt(row, 1).SetNumber(float64(row))
			label := "odd"
			if row%2 == 0 {
				label = "even"
			}
			s.CellAt(row, 2).SetFormula(`"` + label + `"`)
		}
		s.CellAt(1, 4).SetFormula(`SUM(A1:A6000)`)
		s.CellAt(2, 4).SetFormula(`SUMIF(B1:B6000,"even",A1:A6000)`)
		for i, changed := range []float64{1, 101} {
			s.CellAt(1, 1).SetNumber(changed)
			if _, err := wb.Recalculate(spreadsheet.WithWorkers(workers)); err != nil {
				t.Fatal(err)
			}
			sum, _ := s.CellAt(1, 4).Number()
			even, _ := s.CellAt(2, 4).Number()
			if want := 18003000 + changed - 1; sum != want || even != 9003000 {
				t.Errorf("%d workers, pass %d: sum %v, even %v", workers, i, sum, even)
			}
		}
		wb.Close()
	}
}
