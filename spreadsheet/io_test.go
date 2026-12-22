package spreadsheet_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/spreadsheet"
)

// later is a context that is cancelled after it has been asked n times.
type later struct {
	context.Context
	n int
}

func (c *later) Err() error {
	if c.n--; c.n < 0 {
		return context.Canceled
	}
	return nil
}

func TestCancel(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "book.xlsx")
	must(t, os.WriteFile(path, []byte("as it was"), 0o600))
	done, cancel := context.WithCancel(context.Background())
	cancel()
	for name, ctx := range map[string]context.Context{"before": done, "part way": &later{context.Background(), 2}} {
		w := book(t)
		err := w.SaveFileContext(ctx, path)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s: SaveFileContext: %v", name, err)
		}
		b, err := os.ReadFile(path)
		must(t, err)
		check(t, name+": the file", string(b), "as it was")
		left, err := os.ReadDir(dir)
		must(t, err)
		check(t, name+": files", len(left), 1)
	}
	// The format asked for by a path is not kept after a failure.
	w := book(t)
	if err := w.SaveFileContext(&later{context.Background(), 2}, filepath.Join(dir, "m.xlsm")); !errors.Is(err, context.Canceled) {
		t.Errorf("SaveFileContext: %v", err)
	}
	check(t, "format", w.Format().String(), "xlsx")
	for name, ctx := range map[string]context.Context{"before": done, "part way": &later{context.Background(), 2}} {
		if _, err := w.WriteToContext(ctx, io.Discard); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: WriteToContext: %v", name, err)
		}
	}
	for name, ctx := range map[string]context.Context{"before": done, "part way": &later{context.Background(), 3}} {
		if err := w.WriteTextContext(ctx, io.Discard); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: WriteTextContext: %v", name, err)
		}
	}
	if err := spreadsheet.New().WriteTextContext(done, io.Discard); !errors.Is(err, context.Canceled) {
		t.Errorf("an empty workbook: %v", err)
	}
}

// closer records whether it was closed.
type closer struct {
	*bytes.Reader
	bytes.Buffer
	closed bool
}

func (c *closer) Close() error               { c.closed = true; return nil }
func (c *closer) Read(p []byte) (int, error) { return c.Buffer.Read(p) }
func (c *closer) Len() int                   { return c.Buffer.Len() }

func TestWhoCloses(t *testing.T) {
	data := planted(t)
	in := &closer{Reader: bytes.NewReader(data)}
	w, err := spreadsheet.Open(in, int64(len(data)))
	must(t, err)
	must(t, w.Close())
	out := &closer{}
	_, err = w.WriteTo(out)
	must(t, err)
	must(t, w.WriteText(out))
	if in.closed || out.closed {
		t.Error("something of the caller's was closed")
	}

	path := filepath.Join(t.TempDir(), "a.xlsx")
	must(t, os.WriteFile(path, data, 0o600))
	w, err = spreadsheet.OpenFile(path)
	must(t, err)
	must(t, w.Close())
	if err := w.SheetAt(0).Err(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("reading after Close: %v", err)
	}
}

func TestISODates(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	s.Touch()
	sheet := `<worksheet xmlns="` + mainNS + `"><sheetData><row r="1"><c r="A1" t="d"><v>2024-03-01</v></c>` +
		`<c r="B1" t="d"><v>2024-03-01T12:00:00Z</v></c><c r="C1" t="d"><v>no date</v></c></row></sheetData></worksheet>`
	w.Package().Part("/xl/worksheets/sheet1.xml").SetData([]byte(sheet))
	w, err := spreadsheet.OpenBytes(save(t, w))
	must(t, err)
	for _, w := range []*spreadsheet.Workbook{w, reopen(t, w)} {
		s := w.SheetAt(0)
		for at, want := range map[string]float64{"A1": 45352, "B1": 45352.5} {
			c := s.Cell(at)
			n, ok := c.Number()
			d, isDate := c.Date()
			if !ok || !isDate || n != want || c.Type() != spreadsheet.Number || d.Month() != time.March {
				t.Errorf("%s = %v %v, date %v %v", at, n, ok, d, isDate)
			}
		}
		if c := s.Cell("C1"); c.IsDate() || c.Text() != "no date" {
			t.Errorf("C1 = %q", c.Text())
		}
		// The second pass reads the file written back.
		must(t, s.Cell("D1").SetNumber(1))
	}
}
