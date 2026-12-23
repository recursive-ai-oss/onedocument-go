package csv_test

import (
	"io"
	"runtime"
	"testing"

	"recursiveai.org/go/onedocument/csv"
)

// records gives the same record n times without holding more than one.
type records struct {
	n    int
	left []byte
}

func (r *records) Read(p []byte) (int, error) {
	if len(r.left) == 0 {
		if r.n == 0 {
			return 0, io.EOF
		}
		r.n--
		r.left = []byte("alpha,12.5,\"q\"\"uoted\",2020-03-01\r\n")
	}
	n := copy(p, r.left)
	r.left = r.left[n:]
	return n, nil
}

func heap() int64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

func TestStreamingKeepsNoRecords(t *testing.T) {
	// The live heap after the last record but one, read and written.
	held := func(n int) (reading, writing int64) {
		before := heap()
		r := csv.NewReader(&records{n: n})
		for range n - 1 {
			if !r.Next() {
				t.Fatal(r.Err())
			}
		}
		reading = heap() - before
		runtime.KeepAlive(r)
		before = heap()
		w := csv.NewWriter(io.Discard)
		for i := range n - 1 {
			w.Text("alpha")
			w.Number(float64(i))
			w.EndRecord()
		}
		writing = heap() - before
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
		runtime.KeepAlive(w)
		return reading, writing
	}
	held(100) // what a first use sets up is not counted
	r1, w1 := held(10_000)
	r2, w2 := held(100_000)
	t.Logf("held: reading %d and %d bytes, writing %d and %d", r1, r2, w1, w2)
	const flat = 256 << 10
	if r2-r1 > flat || w2-w1 > flat {
		t.Errorf("ten times the records hold %d bytes more read and %d written", r2-r1, w2-w1)
	}
}
