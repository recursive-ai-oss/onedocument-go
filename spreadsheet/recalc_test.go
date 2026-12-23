package spreadsheet_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func recalculate(t *testing.T, w *spreadsheet.Workbook, opts ...spreadsheet.CalcOption) spreadsheet.Recalculation {
	t.Helper()
	got, err := w.Recalculate(opts...)
	ok(t, err)
	return got
}

// fill sets cells from text: a formula with "=", a number or a string.
func fill(t *testing.T, s *spreadsheet.Sheet, cells map[string]any) {
	t.Helper()
	for at, v := range cells {
		c := s.Cell(at)
		switch v := v.(type) {
		case int:
			ok(t, c.SetNumber(float64(v)))
		case float64:
			ok(t, c.SetNumber(v))
		case string:
			if f, is := strings.CutPrefix(v, "="); is {
				ok(t, c.SetFormula(f))
			} else {
				ok(t, c.SetString(v))
			}
		}
	}
}

func spill(t *testing.T, s *spreadsheet.Sheet, at, formula string) {
	t.Helper()
	ref, err := spreadsheet.ParseRef(at)
	ok(t, err)
	ok(t, s.Cell(at).SetSpillFormula(spreadsheet.Cells(ref, ref), formula))
}

func values(w *spreadsheet.Workbook) string {
	var b strings.Builder
	for s := range w.Sheets() {
		for c := range s.Cells() {
			if v := c.Value(); v.Type != spreadsheet.Empty {
				fmt.Fprintf(&b, "%s!%s=%v|%q|%v\n", s.Name(), c.Address(), v.Number, v.Text, v.Bool)
			}
		}
	}
	return b.String()
}

func saved(t *testing.T, w *spreadsheet.Workbook) []byte {
	t.Helper()
	var out bytes.Buffer
	_, err := w.WriteTo(&out)
	ok(t, err)
	return out.Bytes()
}

// randomFormula refers to the rows above row, so that there are no circles.
func randomFormula(rng *rand.Rand, row int) string {
	cell := func() string { return fmt.Sprintf("%c%d", 'A'+rng.IntN(4), 1+rng.IntN(row-1)) }
	area := func() string { return cell() + ":" + cell() }
	switch rng.IntN(9) {
	case 0:
		return "=" + cell() + "+" + cell()
	case 1:
		return "=SUM(" + area() + ")"
	case 2:
		return "=IF(MOD(" + cell() + ",2)=0," + cell() + "," + area() + ")"
	case 3:
		return fmt.Sprintf(`=SUM(INDIRECT("%c"&(1+MOD(%s,%d))))`, 'A'+rng.IntN(4), cell(), row-1)
	case 4:
		return fmt.Sprintf("=SUM(OFFSET(A1,MOD(%s,%d),1))", cell(), row-1)
	case 5:
		return "=Total+" + cell()
	case 6:
		return fmt.Sprintf("=VLOOKUP(%s,$A$1:$B$%d,2)", cell(), row-1)
	case 7:
		return "=COUNT(A1:D" + fmt.Sprint(row-1) + ")"
	}
	return "=MAX(" + area() + "," + cell() + ")"
}

// After any edits of values and formulas, recalculating gives what calculating
// everything gives.
func TestIncrementalEqualsFull(t *testing.T) {
	const rows = 25
	for seed := range 60 {
		rng := rand.New(rand.NewPCG(uint64(seed), 7))
		w := spreadsheet.New()
		s := w.SheetAt(0)
		ok(t, w.DefineName(spreadsheet.DefinedName{Name: "Total", Formula: "SUM(Sheet1!$A$1:$A$3)"}))
		edit := func() {
			row, col := 1+rng.IntN(rows), rng.IntN(4)
			c := s.CellAt(row, col+1)
			switch k := rng.IntN(10); {
			case k < 4 || row < 4:
				ok(t, c.SetNumber(float64(rng.IntN(20))))
			case k < 9:
				fill(t, s, map[string]any{c.Address(): randomFormula(rng, row)})
			default:
				ok(t, c.Clear())
			}
		}
		for range 70 {
			edit()
		}
		// Spills whose length and place in the order depend on the cells.
		spill(t, s, "F1", "SEQUENCE(1+MOD(A20,6))")
		spill(t, s, "G1", "F1#*2")
		fill(t, s, map[string]any{"H1": "=SUM(F1:F9)", "H2": "=F4+G3", "A26": "=F5+1", "H3": `=INDIRECT("G"&(1+MOD(B21,6)))`})
		recalculate(t, w)
		for step := range 12 {
			for range 1 + rng.IntN(3) {
				edit()
			}
			if rng.IntN(4) == 0 {
				c := s.CellAt(2+rng.IntN(5), 6)
				if rng.IntN(2) == 0 {
					ok(t, c.SetNumber(1))
				} else {
					ok(t, c.Clear())
				}
			}
			did := recalculate(t, w)
			if did.Full {
				t.Fatalf("seed %d step %d: everything was computed again", seed, step)
			}
			got := values(w)
			other, err := spreadsheet.OpenBytes(saved(t, w))
			ok(t, err)
			recalculate(t, other)
			if want := values(other); got != want {
				t.Fatalf("seed %d step %d: after edits\n%s\ncalculating everything\n%s", seed, step, got, want)
			}
		}
	}
}

// wide is a sheet with many formulas that do not read each other, several
// levels deep, with lookups, text, dynamic references and spills.
func wide(t *testing.T, rows int) *spreadsheet.Workbook {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	for r := 1; r <= rows; r++ {
		fill(t, s, map[string]any{
			fmt.Sprint("A", r): r,
			fmt.Sprint("B", r): fmt.Sprintf("=A%d*2+RAND()*0", r),
			fmt.Sprint("C", r): fmt.Sprintf("=SUM($B$1:B%d)", r),
			fmt.Sprint("D", r): fmt.Sprintf("=VLOOKUP(A%d,$A$1:$C$%d,3,FALSE)", r, rows),
			fmt.Sprint("E", r): fmt.Sprintf(`="r"&INDIRECT("D%d")&SUBTOTAL(9,C1:C3)`, 1+r%7),
			fmt.Sprint("F", r): fmt.Sprintf("=RANDBETWEEN(1,1000)+Sheet1!C%d", r),
		})
	}
	spill(t, s, "H1", "SEQUENCE(MOD(C10,9)+1)")
	spill(t, s, "J1", "SEQUENCE(MOD(C10,9)+1)*H1#")
	return w
}

func TestWorkersDoNotChangeResults(t *testing.T) {
	data := saved(t, wide(t, 700))
	var first []byte
	for _, workers := range []int{1, 2, 7, 16} {
		w, err := spreadsheet.OpenBytes(data)
		ok(t, err)
		recalculate(t, w, spreadsheet.WithWorkers(workers), spreadsheet.WithRandomSeed(5))
		ok(t, w.SheetAt(0).Cell("A1").SetNumber(100))
		recalculate(t, w, spreadsheet.WithWorkers(workers), spreadsheet.WithRandomSeed(5))
		got := saved(t, w)
		if first == nil {
			first = got
		} else if !bytes.Equal(first, got) {
			t.Errorf("%d workers give another file than 1", workers)
		}
	}
}

// A loaded workbook may be read by several goroutines at once, and saving and
// evaluating are reading.
func TestConcurrentReadsAfterEdits(t *testing.T) {
	w := wide(t, 80)
	recalculate(t, w)
	// Writing brings the record of the used range up to date.
	_, err := w.SheetAt(0).Node().FirstElement().InsertXMLBefore(`<dimension ref="A1"/>`)
	ok(t, err)
	ok(t, w.SheetAt(0).Cell("Z90").SetNumber(1))
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := w.WriteTo(&bytes.Buffer{}); err != nil {
				t.Error(err)
			}
			if _, err := w.SheetAt(0).Cell("K1").Evaluate("SUM(C1:C80)"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
}

func TestRandomChangesAndRepeats(t *testing.T) {
	draws := func(seed uint64) (out [3]float64) {
		w := spreadsheet.New()
		fill(t, w.SheetAt(0), map[string]any{"A1": "=RAND()"})
		for i := range out {
			recalculate(t, w, spreadsheet.WithRandomSeed(seed))
			out[i], _ = w.SheetAt(0).Cell("A1").Number()
		}
		return out
	}
	a := draws(1)
	if a[0] == a[1] || a[1] == a[2] {
		t.Errorf("RAND did not change: %v", a)
	}
	if b := draws(1); a != b {
		t.Errorf("the same seed gave %v then %v", a, b)
	}
	if c := draws(2); a == c {
		t.Errorf("another seed gave the same %v", c)
	}
}

func TestCirclesAndFalseCircles(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	// A3 refers to B1 only in the branch not taken.
	fill(t, s, map[string]any{"A1": "=B1+1", "B1": "=A1+1", "C1": "=A1+5",
		"A2": 0, "A3": "=IF(A2,B3,7)", "B3": "=A3+1", "C3": "=SUM(OFFSET(C3,-2,-2))"})
	did := recalculate(t, w)
	if fmt.Sprint(did.Circular) != "[[Sheet1!A1 Sheet1!B1]]" {
		t.Errorf("circular references: %v", did.Circular)
	}
	for at, want := range map[string]float64{"A1": 0, "C1": 5, "A3": 7, "B3": 8, "C3": 0} {
		if got, _ := s.Cell(at).Number(); got != want {
			t.Errorf("%s = %v, want %v", at, got, want)
		}
	}
}

// A long chain written from the bottom up needs neither recursion nor a pass
// for each link.
func TestLongChains(t *testing.T) {
	const n = 30000
	w := spreadsheet.New()
	s := w.SheetAt(0)
	for r := 1; r < n; r++ {
		ok(t, s.CellAt(r, 1).SetFormula(fmt.Sprintf("A%d+1", r+1)))
		ok(t, s.CellAt(r, 2).SetFormula(fmt.Sprintf(`INDIRECT("A%d")`, r)))
	}
	ok(t, s.CellAt(n, 1).SetNumber(1))
	fill(t, s, map[string]any{"C1": "=SUM(B:B)"})
	recalculate(t, w)
	ok(t, s.CellAt(n, 1).SetNumber(2))
	recalculate(t, w)
	if got, _ := s.Cell("A1").Number(); got != n+1 {
		t.Errorf("A1 = %v", got)
	}
	if got, _ := s.Cell("B1").Number(); got != n+1 {
		t.Errorf("B1 = %v", got)
	}
}

func TestCancelled(t *testing.T) {
	w := spreadsheet.New()
	fill(t, w.SheetAt(0), map[string]any{"A1": "=1+1"})
	ctx, cancel := context.WithCancel(context.Background())
	stop := calc.NewRegistry()
	ok(t, stop.Register(calc.Function{Name: "STOP", Eval: func(*calc.Call, []calc.Value) calc.Value {
		cancel()
		return calc.NumberValue(1)
	}}))
	fill(t, w.SheetAt(0), map[string]any{"A2": "=A1+STOP()"})
	if _, err := w.RecalculateContext(ctx, spreadsheet.WithFunctions(stop)); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	did := recalculate(t, w, spreadsheet.WithFunctions(stop))
	if got, _ := w.SheetAt(0).Cell("A2").Number(); !did.Full || got != 3 {
		t.Errorf("after cancelling: full %v, A2 = %v", did.Full, got)
	}
}

// Sheets whose values come out as they were keep their bytes.
func TestUnchangedSheetsAreNotRewritten(t *testing.T) {
	w := spreadsheet.New()
	fill(t, w.SheetAt(0), map[string]any{"A1": 2, "B1": "=A1*3"})
	recalculate(t, w)
	data := saved(t, w)
	again, err := spreadsheet.OpenBytes(data)
	ok(t, err)
	before := saved(t, again)
	recalculate(t, again)
	if !bytes.Equal(before, saved(t, again)) {
		t.Error("recalculating a calculated workbook changed the file")
	}
}

// A data table whose input cell is empty gives it values that ranges see too.
func TestGoalSeekOnAnEmptyCellInARange(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	fill(t, s, map[string]any{"A1": 1, "A3": 3, "B1": "=SUM(A1:A3)*2"})
	got, err := w.GoalSeek(s.Cell("B1"), 20, s.Cell("A2"), spreadsheet.GoalSeekOptions{})
	ok(t, err)
	if !got.Found || got.Input < 5.999 || got.Input > 6.001 {
		t.Errorf("got %+v", got)
	}
	if _, err := w.GoalSeek(s.Cell("A1"), 1, s.Cell("A2"), spreadsheet.GoalSeekOptions{}); !errors.Is(err, spreadsheet.ErrGoalTarget) {
		t.Errorf("err = %v", err)
	}
}

// Each address here is only known once the next value is, so the order cannot
// be found from the formulas.
func TestAddressesThatDependOnResults(t *testing.T) {
	const n = 200
	w := spreadsheet.New()
	s := w.SheetAt(0)
	for r := 1; r < n; r++ {
		ok(t, s.CellAt(r, 1).SetFormula(fmt.Sprintf("INDIRECT(B%d)+1", r)))
		ok(t, s.CellAt(r, 2).SetFormula(fmt.Sprintf(`IF(A%d>0,"A%d","Z1")`, r+1, r+1)))
	}
	ok(t, s.CellAt(n, 1).SetNumber(1))
	did := recalculate(t, w)
	if got, _ := s.Cell("A1").Number(); got != n || did.Unsettled || len(did.Circular) != 0 {
		t.Errorf("A1 = %v, %+v", got, did)
	}
}

// An array formula over more cells than a computed array may have is left
// alone.
func TestHugeArrayRanges(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	whole, err := spreadsheet.ParseRange("A1:E1048576")
	ok(t, err)
	ok(t, s.Cell("A1").SetArrayFormula(whole, "1"))
	recalculate(t, w)
	if n := s.NumCells(); n != 1 {
		t.Errorf("%d cells were filled", n)
	}
}

// The name of a table alone stands for its rows, which formulas may fill.
func TestTableNamedAlone(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	fill(t, s, map[string]any{"A1": "Qty", "A2": 1, "C1": "=SUM(Stock)", "D1": "=C1*10", "B9": 5})
	g, err := spreadsheet.ParseRange("A1:A3")
	ok(t, err)
	_, err = s.AddTable("Stock", g, spreadsheet.TableOptions{})
	ok(t, err)
	ok(t, s.Cell("A3").SetFormula("B9"))
	recalculate(t, w)
	ok(t, s.Cell("B9").SetNumber(100))
	recalculate(t, w)
	if got, _ := s.Cell("D1").Number(); got != 1010 {
		t.Errorf("D1 = %v, want 1010", got)
	}
}
