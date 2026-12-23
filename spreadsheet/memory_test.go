package spreadsheet_test

import (
	"io"
	"runtime"
	"strconv"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/spreadsheet"
)

// flat is how much the live heap may differ between a sheet and one ten times
// as long: what a collection leaves uncertain, far under a byte a cell.
const flat = 256 << 10

func grew(from, to uint64) int64 { return int64(to) - int64(from) }

// mixedSheet writes rows of every kind of value, with the same few strings.
func mixedSheet(sw *spreadsheet.StreamWriter, rows int, at func(row int)) error {
	sheet, err := sw.NewSheet("S", spreadsheet.SheetOptions{})
	if err != nil {
		return err
	}
	day := time.Date(2020, 3, 1, 0, 0, 0, 0, time.UTC)
	values := make([]any, 20)
	for i := range values {
		switch i % 4 {
		case 0:
			values[i] = float64(i) + 0.5
		case 1:
			values[i] = "text " + strconv.Itoa(i)
		case 2:
			values[i] = i%8 == 2
		case 3:
			values[i] = day.AddDate(0, 0, i)
		}
	}
	for r := range rows {
		if err := sheet.WriteRow(values...); err != nil {
			return err
		}
		if at != nil {
			at(r)
		}
	}
	return nil
}

func mixedBook(t testing.TB, rows int) []byte {
	return written(t, func(sw *spreadsheet.StreamWriter) error { return mixedSheet(sw, rows, nil) })
}

func TestStreamWritingKeepsNoRows(t *testing.T) {
	// The live heap just before the last row.
	held := func(rows int) int64 {
		before := heap()
		var during uint64
		sw := spreadsheet.NewStreamWriter(io.Discard)
		must(t, mixedSheet(sw, rows, func(r int) {
			if r == rows-1 {
				during = heap()
			}
		}))
		must(t, sw.Close())
		return grew(before, during)
	}
	held(100) // what a first use sets up is not counted
	short, long := held(2_000), held(20_000)
	t.Logf("held while writing: %d bytes at 2,000 rows, %d at 20,000", short, long)
	if long-short > flat {
		t.Errorf("writing holds %d bytes more for ten times the rows", long-short)
	}
}

func TestStreamWritingAllocatesNothingPerCell(t *testing.T) {
	sw := spreadsheet.NewStreamWriter(io.Discard)
	sheet, err := sw.NewSheet("S", spreadsheet.SheetOptions{})
	must(t, err)
	// The values are boxed once, so that what is counted is the writer's own.
	values := []any{12345, 0.25, "shared", true, "a longer shared string"}
	must(t, sheet.WriteRow(values...))
	if n := testing.AllocsPerRun(5_000, func() { must(t, sheet.WriteRow(values...)) }); n != 0 {
		t.Errorf("%v allocations a row", n)
	}
	must(t, sw.Close())
}

func TestStreamReadingKeepsNoRows(t *testing.T) {
	held := func(rows int) int64 {
		w := opened(t, mixedBook(t, rows))
		before := heap()
		rs, err := w.SheetAt(0).Stream()
		must(t, err)
		defer rs.Close()
		for range rows - 1 {
			_, err := rs.Next()
			must(t, err)
		}
		during := heap()
		runtime.KeepAlive(w)
		runtime.KeepAlive(rs)
		return grew(before, during)
	}
	held(100)
	short, long := held(2_000), held(20_000)
	t.Logf("held while reading: %d bytes at 2,000 rows, %d at 20,000", short, long)
	if long-short > flat {
		t.Errorf("reading holds %d bytes more for ten times the rows", long-short)
	}
}

func TestStreamReadsValuesWithoutAllocating(t *testing.T) {
	rs, err := opened(t, mixedBook(t, 3000)).SheetAt(0).Stream()
	must(t, err)
	defer rs.Close()
	for range 100 {
		_, err := rs.Next()
		must(t, err)
	}
	var chars int
	allocs := testing.AllocsPerRun(2000, func() {
		row, err := rs.Next()
		if err != nil {
			t.Fatal(err)
		}
		for i := range row.Cells {
			if c := &row.Cells[i]; c.Type == spreadsheet.String {
				chars += len(c.Text())
			}
		}
	})
	// The decompressor may allocate now and then; twenty cells a row do not.
	if allocs > 1 || chars == 0 {
		t.Errorf("%v allocations per row", allocs)
	}
}

func TestOpenDoesNotReadSheets(t *testing.T) {
	// The bytes allocated by opening.
	cost := func(data []byte) int64 {
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		w, err := spreadsheet.OpenBytes(data)
		runtime.ReadMemStats(&b)
		must(t, err)
		runtime.KeepAlive(w)
		return grew(a.TotalAlloc, b.TotalAlloc)
	}
	// large has strings and a formula column as well as numbers.
	small, big := large(t, 20), large(t, 5_000)
	cost(small)
	s, l := cost(small), cost(big)
	t.Logf("opening allocates %d bytes at 20 rows, %d at 5,000", s, l)
	if l-s > flat {
		t.Errorf("opening allocates %d bytes more for a longer sheet", l-s)
	}
}
