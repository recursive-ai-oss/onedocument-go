package spreadsheet_test

import (
	"runtime"
	"testing"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// Formulas that do not read each other are computed before any of their results
// is stored. Large results are not all held until then.
func TestManyLargeResultsAreNotHeld(t *testing.T) {
	var held uint64
	probe := calc.NewRegistry()
	ok(t, probe.Register(calc.Function{Name: "HEAP", Volatile: true, Eval: func(*calc.Call, []calc.Value) calc.Value {
		var m runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m)
		held = m.HeapAlloc
		return calc.NumberValue(1)
	}}))
	w := spreadsheet.New()
	s := w.SheetAt(0)
	const n = 40
	for i := range n {
		// Each spill has no room, so that only the waiting results take memory.
		at := spreadsheet.Ref{Row: 1, Column: i + 1}
		ok(t, s.Cell(at.String()).SetSpillFormula(spreadsheet.Cells(at, at), "SEQUENCE(100000)"))
		ok(t, s.Cell(spreadsheet.Ref{Row: 2, Column: i + 1}.String()).SetNumber(1))
	}
	ok(t, s.Cell("BA1").SetFormula("HEAP()"))
	var before runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	did := recalculate(t, w, spreadsheet.WithFunctions(probe), spreadsheet.WithWorkers(1))
	if did.SpillErrors != n {
		t.Errorf("%d of %d spills had no room", did.SpillErrors, n)
	}
	// All the results at once are some 200 MB.
	if grown := int64(held) - int64(before.HeapAlloc); grown > 100<<20 {
		t.Errorf("%d MB held", grown>>20)
	}
}

// A result that was computed again is the one stored.
func TestLargeResultsComputedAgain(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	const n, rows = 6, 200_000
	for i := range n {
		at := spreadsheet.Ref{Row: 1, Column: i + 1}
		ok(t, s.Cell(at.String()).SetSpillFormula(spreadsheet.Cells(at, at), "SEQUENCE(200000)*"+at.String()[:1]+"$200001"))
		ok(t, s.Cell(spreadsheet.Ref{Row: rows + 1, Column: i + 1}.String()).SetNumber(float64(i+1)))
	}
	recalculate(t, w)
	for i := range n {
		if got, _ := s.Cell(spreadsheet.Ref{Row: rows, Column: i + 1}.String()).Number(); got != float64(rows*(i+1)) {
			t.Errorf("column %d: %v", i+1, got)
		}
	}
}
