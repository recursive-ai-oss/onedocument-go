package presentation

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestCancelled(t *testing.T) {
	p := deck(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	path := filepath.Join(t.TempDir(), "deck.pptx")
	check(t, os.WriteFile(path, []byte("as it was"), 0o600))
	if err := p.SaveFileContext(ctx, path); !errors.Is(err, context.Canceled) {
		t.Error("SaveFileContext:", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "as it was" {
		t.Errorf("the destination holds %q, %v", b, err)
	}
	if list, err := os.ReadDir(filepath.Dir(path)); err != nil || len(list) != 1 {
		t.Error("files left beside the destination:", list, err)
	}
	if _, err := p.WriteToContext(ctx, io.Discard); !errors.Is(err, context.Canceled) {
		t.Error("WriteToContext:", err)
	}
	if err := p.WriteTextContext(ctx, io.Discard); !errors.Is(err, context.Canceled) {
		t.Error("WriteTextContext:", err)
	}
}

// closer records whether it was closed.
type closer struct {
	*bytes.Reader
	bytes.Buffer
	closed bool
}

func (c *closer) Read(b []byte) (int, error) { return c.Buffer.Read(b) }
func (c *closer) Len() int                   { return c.Buffer.Len() }
func (c *closer) Close() error               { c.closed = true; return nil }

func TestWhoCloses(t *testing.T) {
	data := save(t, deck(t))
	r := &closer{Reader: bytes.NewReader(data)}
	p, err := Open(r, int64(len(data)))
	check(t, err)
	_, err = p.WriteTo(r)
	check(t, err)
	check(t, p.WriteText(r))
	check(t, p.Close())
	if r.closed {
		t.Error("a reader or writer of the caller's was closed")
	}
	// The reader still serves parts after Close.
	if p.Slide(1).Title() != "Agenda" {
		t.Error("the reader is no longer used")
	}

	path := filepath.Join(t.TempDir(), "deck.pptx")
	check(t, os.WriteFile(path, data, 0o600))
	p, err = OpenFile(path)
	check(t, err)
	s := p.Slide(1) // listed, but its part not yet read
	check(t, p.Close())
	if err := s.Load(); !errors.Is(err, os.ErrClosed) {
		t.Error("the file opened by OpenFile is still open:", err)
	}
}
