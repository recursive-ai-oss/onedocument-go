package spreadsheet_test

import (
	"errors"
	"io"
	"sync"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// A stream left early hands its decompressor back while others are reading.
// None of them may see another's data, and a closed stream reads nothing.
func TestStreamsLeftEarly(t *testing.T) {
	const rows, cols = 4000, 8
	w := opened(t, numberBook(t, rows, cols))
	defer w.Close()

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 6 {
				// Every third stream is read to its end, the rest are
				// closed from inside the loop.
				stop := 1 + (g*7+i*311)%rows
				if i%3 == 2 {
					stop = rows + 1
				}
				if err := readRows(w, stop, rows, cols); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func readRows(w *spreadsheet.Workbook, stop, rows, cols int) error {
	rs, err := w.SheetAt(0).Stream()
	if err != nil {
		return err
	}
	defer rs.Close()
	n := 0
	for row, err := range rs.Rows() {
		if err != nil {
			return err
		}
		if len(row.Cells) != cols || row.Cells[cols-1].Number != float64(n*1000+cols-1)+0.5 {
			return errors.New("a row holds the wrong cells")
		}
		if n++; n == stop {
			break
		}
	}
	if want := min(stop, rows); n != want {
		return errors.New("rows are missing")
	}
	if err := rs.Close(); err != nil && stop > rows {
		return err
	}
	if err := rs.Close(); err != nil {
		return err
	}
	// A stream that reached its end goes on saying so.
	_, err = rs.Next()
	if stop > rows && err == io.EOF || stop <= rows && errors.Is(err, diag.ErrInvalid) {
		return nil
	}
	return errors.New("a closed stream still reads")
}
