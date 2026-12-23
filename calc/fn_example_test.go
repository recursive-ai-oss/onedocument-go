package calc_test

import (
	"context"
	"fmt"

	"recursiveai.org/go/onedocument/calc"
)

// The same seed gives the same numbers, so a result can be reproduced.
func ExampleWithRandomSeed() {
	f, err := calc.Parse("RANDBETWEEN(1,1000000)")
	if err != nil {
		fmt.Println(err)
		return
	}
	draw := func(seed uint64) float64 {
		v, _ := calc.NewEvaluator(nil, calc.WithRandomSeed(seed)).Eval(context.Background(), f, calc.Cell{})
		return v.Num()
	}
	fmt.Println(draw(7) == draw(7), draw(7) == draw(8))
	// Output: true false
}

// numbers is a column holding 1, 2, 3 whose second row is hidden.
type numbers struct{}

func (numbers) Cell(c calc.Cell) calc.Value {
	if c.Column == 1 && c.Row <= 3 {
		return calc.NumberValue(float64(c.Row))
	}
	return calc.Value{}
}

func (n numbers) Cells(a calc.Area, visit func(int, int, calc.Value) bool) {
	for row := a.Row1; row <= min(a.Row2, 3); row++ {
		if a.Column1 == 1 && !visit(row, 1, n.Cell(calc.Cell{Row: row, Column: 1})) {
			return
		}
	}
}

func (numbers) RowHidden(_ string, row int) (byHand, byFilter bool) { return row == 2, false }
func (numbers) IsSubtotal(calc.Cell) bool                           { return false }

func ExampleSubtotalResolver() {
	f, err := calc.Parse("SUBTOTAL(9,A1:A3)&\" \"&SUBTOTAL(109,A1:A3)")
	if err != nil {
		fmt.Println(err)
		return
	}
	v, _ := calc.NewEvaluator(numbers{}).Eval(context.Background(), f, calc.Cell{Row: 5, Column: 1})
	fmt.Println(v.Str())
	// Output: 6 4
}
