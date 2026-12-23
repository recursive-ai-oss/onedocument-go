package calc_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/calc"
)

func ExampleRemapRows() {
	f, _ := calc.Parse("A2+SUM(A2:A2)")
	// Row 2 now stands three times, in rows 2 to 4.
	g, _ := f.Adjust("Sheet1", calc.RemapRows{Sheet: "Sheet1", Map: func(from, to int, cell bool) (int, int, bool) {
		if cell {
			return 2, 2, true
		}
		return 2, 4, true
	}})
	fmt.Println(g.Format(calc.Stored()))
	// Output:
	// A2+SUM(A2:A4)
}

func ExampleRemapColumns() {
	f, _ := calc.Parse("B1")
	g, _ := f.Adjust("Sheet1", calc.RemapColumns{Sheet: "Sheet1", Map: func(int, int, bool) (int, int, bool) {
		return 0, 0, false
	}})
	fmt.Println(g.Format(calc.Stored()))
	// Output:
	// #REF!
}
