package xlsb_test

import (
	"bytes"
	"runtime"
	"testing"

	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xlsb"
)

func long(t testing.TB, rows int) []byte {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	for row := 1; row <= rows; row++ {
		for col := 1; col <= 8; col++ {
			c := s.CellAt(row, col)
			err := c.SetNumber(float64(row*col) + 0.5)
			if col == 8 {
				err = c.SetString("text")
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	var b bytes.Buffer
	if _, err := xlsb.Write(&b, w); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestStreamOpensAndReadsWithoutHoldingRows(t *testing.T) {
	stats := func() (m runtime.MemStats) {
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&m)
		return m
	}
	// The bytes opening allocates, and those held near the end of the sheet.
	measure := func(data []byte, rows int) (opening, held int64) {
		a := stats()
		s, err := xlsb.OpenStreamBytes(data)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		var b runtime.MemStats
		runtime.ReadMemStats(&b)
		opening = int64(b.TotalAlloc - a.TotalAlloc)
		rr, err := s.Rows(0)
		if err != nil {
			t.Fatal(err)
		}
		defer rr.Close()
		for range rows - 1 {
			if _, err := rr.Next(); err != nil {
				t.Fatal(err)
			}
		}
		c := stats()
		runtime.KeepAlive(rr)
		return opening, int64(c.HeapAlloc) - int64(a.HeapAlloc)
	}
	short, big := long(t, 500), long(t, 5_000)
	measure(short, 500)
	o1, h1 := measure(short, 500)
	o2, h2 := measure(big, 5_000)
	t.Logf("opening allocates %d and %d bytes; reading holds %d and %d", o1, o2, h1, h2)
	const flat = 256 << 10
	if o2-o1 > flat || h2-h1 > flat {
		t.Errorf("ten times the rows cost %d bytes more to open and %d more to read", o2-o1, h2-h1)
	}
}
