package opc_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onedocument/opc"
)

// closer records whether a caller's stream was closed.
type closer struct{ closed bool }

func (c *closer) Close() error { c.closed = true; return nil }

func smallPackage(t *testing.T) []byte {
	t.Helper()
	p := opc.New()
	if _, err := p.Add("/data/item.xml", "application/xml", []byte("<item/>")); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := p.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCancelledSaveLeavesTheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.zip")
	if err := os.WriteFile(path, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := opc.OpenBytes(smallPackage(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := p.SaveFileContext(ctx, path); !errors.Is(err, context.Canceled) {
		t.Errorf("SaveFileContext: %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "before" {
		t.Errorf("the file was changed to %q", got)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("%d files left in the folder, want 1", len(left))
	}
	if _, err := p.WriteToContext(ctx, new(bytes.Buffer)); !errors.Is(err, context.Canceled) {
		t.Errorf("WriteToContext: %v", err)
	}
}

func TestTheCallersStreamStaysOpen(t *testing.T) {
	data := smallPackage(t)
	in := struct {
		*bytes.Reader
		*closer
	}{bytes.NewReader(data), new(closer)}
	out := struct {
		*bytes.Buffer
		*closer
	}{new(bytes.Buffer), new(closer)}
	p, err := opc.Open(in, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.WriteTo(out); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if in.closed || out.closed {
		t.Errorf("closed the caller's reader: %t, writer: %t", in.closed, out.closed)
	}
}
