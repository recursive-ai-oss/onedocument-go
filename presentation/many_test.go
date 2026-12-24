package presentation_test

import (
	"runtime"
	"testing"

	"recursiveai.org/go/onedocument/presentation"
)

// Asking for a cell does not list the table again.
func TestCellsOfALongTable(t *testing.T) {
	const rows = 1000
	p := presentation.New()
	s, err := p.AddSlide(p.Layout("Blank"))
	if err != nil {
		t.Fatal(err)
	}
	shape, err := s.AddTable(rows, 1, presentation.Rect{Width: 4000000, Height: 4000000})
	if err != nil {
		t.Fatal(err)
	}
	table, _ := shape.Table()
	allocations := mallocs(func() {
		for i := range table.Rows() {
			if table.Cell(i, 0) == nil || table.RowHeight(i) == 0 {
				t.Fatal("no cell", i)
			}
		}
	})
	t.Log(allocations)
	if allocations > 6*rows {
		t.Errorf("%d allocations for %d rows", allocations, rows)
	}
}

// mallocs counts the allocations of one call.
func mallocs(work func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	work()
	runtime.ReadMemStats(&after)
	return after.Mallocs - before.Mallocs
}
