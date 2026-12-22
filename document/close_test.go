package document_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onedocument/document"
)

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := t.TempDir()
	path := filepath.Join(dir, "a.docx")
	if err := os.WriteFile(path, []byte("as it was"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := document.New()
	if err := d.SaveFileContext(ctx, path); !errors.Is(err, context.Canceled) {
		t.Errorf("SaveFileContext: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "as it was" {
		t.Errorf("the destination changed: %q %v", got, err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Errorf("left behind: %v %v", files, err)
	}
	if _, err := d.WriteToContext(ctx, io.Discard); !errors.Is(err, context.Canceled) {
		t.Errorf("WriteToContext: %v", err)
	}
}

type readerAt struct {
	*bytes.Reader
	closed bool
}

func (r *readerAt) Close() error { r.closed = true; return nil }

type writer struct {
	bytes.Buffer
	closed bool
}

func (w *writer) Close() error { w.closed = true; return nil }

func TestWhoCloses(t *testing.T) {
	var w writer
	if _, err := document.New().WriteTo(&w); err != nil {
		t.Fatal(err)
	}
	r := &readerAt{Reader: bytes.NewReader(w.Bytes())}
	d, err := document.Open(r, r.Size())
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil || r.closed || w.closed {
		t.Errorf("closed what the caller passed in: reader %v, writer %v, %v", r.closed, w.closed, err)
	}
	if _, err := d.Body(); err != nil {
		t.Errorf("the caller's reader is still in use: %v", err)
	}

	path := filepath.Join(t.TempDir(), "a.docx")
	if err := os.WriteFile(path, w.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if d, err = document.OpenFile(path); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Body(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("the file opened here is not closed: %v", err)
	}
}
