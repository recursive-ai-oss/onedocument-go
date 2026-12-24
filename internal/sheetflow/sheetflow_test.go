package sheetflow

import (
	"context"
	"runtime"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// A cell of the tree takes many times the memory of a cell of a sheet, so a
// long sheet must not be held as a tree.
func TestLongSheetIsNotHeldAsATree(t *testing.T) {
	const n = 20_000
	wb := spreadsheet.New()
	sheet := wb.SheetAt(0)
	for row := 1; row <= n; row++ {
		if err := sheet.CellAt(row, 1).SetNumber(1); err != nil {
			t.Fatal(err)
		}
	}
	heap := func() int64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	before := heap()
	doc, err := Convert(wb, "html", false, &diag.LossReport{}, stop.New(context.Background()))
	if err != nil {
		t.Fatal(err)
	}
	if held := (heap() - before) / n; held > 300 {
		t.Errorf("%d bytes held for each cell", held)
	}
	table := doc.Blocks[0].Blocks[1].Table
	for range 2 { // the rows can be made again
		rows := 0
		for r := range table.All() {
			if len(r.Cells) != 1 || r.Cells[0].Blocks[0].PlainText() != "1" {
				t.Fatalf("row %d: %+v", rows+1, r.Cells)
			}
			rows++
		}
		if rows != n {
			t.Fatalf("%d rows", rows)
		}
	}
	runtime.KeepAlive(wb)
}
