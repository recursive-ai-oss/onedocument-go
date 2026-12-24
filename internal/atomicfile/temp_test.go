package atomicfile

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestWriteLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	unchanged := func(when string) {
		t.Helper()
		if got := names(t, dir); len(got) != 1 {
			t.Errorf("%s: %v", when, got)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != "old" {
			t.Errorf("%s: the file holds %q, %v", when, b, err)
		}
	}

	failed := errors.New("failed")
	err := Write(context.Background(), path, nil, func(w io.Writer) error {
		// A process killed here has made nothing yet.
		unchanged("before the first byte")
		if _, err := io.WriteString(w, "half"); err != nil {
			return err
		}
		return failed
	})
	if err != failed {
		t.Error(err)
	}
	unchanged("after an error")

	ctx, cancel := context.WithCancel(context.Background())
	err = Write(ctx, path, nil, func(w io.Writer) error {
		if _, err := io.WriteString(w, "half"); err != nil {
			return err
		}
		cancel()
		_, err := io.WriteString(w, "more")
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	unchanged("after cancelling")

	func() {
		defer func() { recover() }()
		Write(context.Background(), path, nil, func(w io.Writer) error {
			io.WriteString(w, "half")
			panic("in the middle")
		})
	}()
	unchanged("after a panic")
}

func TestWriteOfNothingAndNowhere(t *testing.T) {
	dir := t.TempDir()
	nothing := func(io.Writer) error { return nil }
	if err := Write(context.Background(), filepath.Join(dir, "empty"), nil, nothing); err != nil {
		t.Fatal(err)
	}
	if got := names(t, dir); len(got) != 1 || got[0] != "empty" {
		t.Error(got)
	}
	// The failure to make the file is what is reported, however the writer
	// passes it on.
	err := Write(context.Background(), filepath.Join(dir, "no", "out"), nil, func(w io.Writer) error {
		if _, err := io.WriteString(w, "x"); err != nil {
			return errors.New("could not write")
		}
		return nil
	})
	if !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}
}
