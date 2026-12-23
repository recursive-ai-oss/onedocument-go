package calc_test

import (
	"context"
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

// cells answers each cell with a number naming it.
type cells struct{}

func (cells) Cell(c calc.Cell) calc.Value { return calc.NumberValue(float64(c.Row*1000 + c.Column)) }

func (c cells) Cells(a calc.Area, visit func(row, col int, v calc.Value) bool) {
	for r := a.Row1; r <= min(a.Row2, 30); r++ {
		for k := a.Column1; k <= min(a.Column2, 12); k++ {
			if !visit(r, k, c.Cell(calc.Cell{Row: r, Column: k})) {
				return
			}
		}
	}
}

func ExampleEvaluator_EvalShifted() {
	f, _ := calc.Parse("A1*2+$A$1")
	e := calc.NewEvaluator(cells{})
	// The formula of B1, filled down to B5.
	for row := 1; row <= 5; row += 4 {
		v, _ := e.EvalShifted(context.Background(), f, calc.Cell{Row: row, Column: 2}, row-1, 0)
		fmt.Println(v)
	}
	// Output:
	// 3003
	// 11003
}

func TestEvalShiftedMatchesShift(t *testing.T) {
	seen := calc.NewRegistry()
	// A function of the caller's that reads its argument's tree.
	err := seen.Register(calc.Function{Name: "SPELLED", MinArgs: 1, MaxArgs: 1, Lazy: func(_ *calc.Call, args []calc.Node) calc.Value {
		return calc.TextValue((&calc.Formula{Root: args[0]}).String())
	}})
	if err != nil {
		t.Fatal(err)
	}
	e := calc.NewEvaluator(cells{}, calc.WithFunctions(seen))
	at := calc.Cell{Sheet: "Sheet1", Row: 9, Column: 9}
	for _, text := range []string{
		"B2", "$B2", "B$2", "$B$2", "SUM(B2:C4)", "SUM(C4:$A$1)", "SUM(2:3)", "SUM(B:C)", "SUM($B:C)",
		"B2-C3", "-B2", "(B2)", "ROW(B2)+COLUMN(C3)", "SUM((B2,C3))", "SUM(B2:C3 C3:D4)",
		"IF(B2>0,C3,D4)", "IFERROR(1/0,E5)", "LET(x,B2,x+C3)", "LAMBDA(x,x+B2)(C3)",
		"LET(f,LAMBDA(x,x+B2),f(C3))", "SUM(MAP(B2:B4,LAMBDA(x,x+$A1)))", "SUM(OFFSET(B2,1,1,2,2))",
		`INDIRECT("B2")+B2`, `LAMBDA(INDIRECT("C3"))()+C3`, "SUM({1,2}*B2)", "SPELLED(B2:$C3)",
		"LET(f,LAMBDA(x,SPELLED(B2)),f(1))",
	} {
		f, err := calc.Parse(text)
		if err != nil {
			t.Fatal(text, err)
		}
		for _, d := range [][2]int{{0, 0}, {3, 2}, {-1, -1}, {-3, 0}, {0, -3}, {calc.MaxRows - 2, 0}} {
			want, err1 := e.Eval(context.Background(), f.Shift(d[0], d[1]), at)
			got, err2 := e.EvalShifted(context.Background(), f, at, d[0], d[1])
			if fmt.Sprint(got, err2) != fmt.Sprint(want, err1) {
				t.Errorf("%s shifted %v: %v %v, want %v %v", text, d, got, err2, want, err1)
			}
		}
	}
}

func TestEvalShiftedDoesNotCopy(t *testing.T) {
	f, err := calc.Parse("A1*B1+C1*D1-E1/F1+G1*H1")
	if err != nil {
		t.Fatal(err)
	}
	e := calc.NewEvaluator(cells{})
	allocs := func(rows int) float64 {
		return testing.AllocsPerRun(100, func() {
			if _, err := e.EvalShifted(context.Background(), f, calc.Cell{Row: 9, Column: 9}, rows, 0); err != nil {
				t.Fatal(err)
			}
		})
	}
	// A copy of the tree is some fifteen allocations.
	if here, moved := allocs(0), allocs(7); moved > here+4 {
		t.Errorf("a shifted formula allocates %v times, the formula itself %v", moved, here)
	}
}
