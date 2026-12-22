package ole_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/ole"
)

func Example() {
	f := ole.New()
	_ = f.AddStream("/Pool/note", []byte("hello"))
	var b bytes.Buffer
	if _, err := f.WriteTo(&b); err != nil {
		fmt.Println(err)
		return
	}
	g, err := ole.OpenBytes(b.Bytes())
	if err != nil {
		fmt.Println(err)
		return
	}
	for e := range g.Entries() {
		fmt.Println(e.Path, e.Storage, e.Size)
	}
	data, err := g.ReadFile("/pool/NOTE")
	fmt.Printf("%s %v\n", data, err)
	// Output:
	// /Pool true 0
	// /Pool/note false 5
	// hello <nil>
}

func write(t *testing.T, f *ole.File) []byte {
	t.Helper()
	var b bytes.Buffer
	if _, err := f.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestEditKeepsMetadataAndUntouchedFilesAreTheSame(t *testing.T) {
	class, err := ole.ParseCLSID("{00020906-0000-0000-C000-000000000046}")
	if err != nil || class.String() != "00020906-0000-0000-c000-000000000046" || class[0] != 6 {
		t.Fatal(class, err)
	}
	when := time.Date(2020, 1, 2, 3, 4, 5, 600, time.UTC)
	f := ole.New()
	meta := ole.Metadata{Class: class, StateBits: 7, Created: when, Modified: when}
	for _, err := range []error{f.SetStorage("/a/b", meta), f.SetStorage("/", meta),
		f.AddStream("/a/b/big", bytes.Repeat([]byte("x"), 9000)), f.AddStream("/a/b/small", []byte("s"))} {
		if err != nil {
			t.Fatal(err)
		}
	}
	first := write(t, f)
	g, err := ole.OpenBytes(first)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(write(t, g), first) || g.Modified() {
		t.Error("an unchanged file was rewritten")
	}
	if !g.Remove("/A/B/Small") || g.Remove("/a/b/small") || g.Remove("/") {
		t.Error("Remove")
	}
	h, err := ole.OpenBytes(write(t, g))
	if err != nil {
		t.Fatal(err)
	}
	e, _ := h.Stat("a/b")
	if e.Metadata != meta {
		t.Errorf("metadata = %+v", e.Metadata)
	}
	if r := h.Root(); r.Class != class || !r.Created.IsZero() || !r.Modified.Equal(when) {
		t.Errorf("root = %+v", r)
	}
	if _, err := h.ReadFile("a/b/small"); !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}
	if data, err := h.ReadFile("a/b/big"); err != nil || len(data) != 9000 {
		t.Error(len(data), err)
	}
}

func TestRefusals(t *testing.T) {
	f := ole.New(ole.WithLimits(diag.Limits{MaxParts: 3, MaxStorageDepth: 2}))
	if err := f.AddStream("/Big", nil); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/" + strings.Repeat("x", 32), "/a:b", "/big", "/Big/under", "/", ""} {
		if err := f.AddStream(path, nil); !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("%q: %v", path, err)
		}
	}
	for _, path := range []string{"a/b/c", "a/b"} {
		if err := f.AddStream(path, nil); path == "a/b/c" && !errors.Is(err, diag.ErrLimit) {
			t.Errorf("%q: %v", path, err)
		}
	}
	if err := f.AddStream("one-too-many", nil); !errors.Is(err, diag.ErrLimit) {
		t.Error(err)
	}
	// The limits hold when reading too.
	deep := ole.New()
	_ = deep.AddStream("a/b/c", nil)
	if _, err := ole.OpenBytes(write(t, deep), ole.WithLimits(diag.Limits{MaxStorageDepth: 2})); !errors.Is(err, diag.ErrLimit) {
		t.Error(err)
	}
	if _, err := ole.OpenBytes([]byte("not one")); !errors.Is(err, diag.ErrFormat) {
		t.Error(err)
	}
}

func TestSaveOverTheOpenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.bin")
	f := ole.New()
	_ = f.AddStream("keep", bytes.Repeat([]byte("k"), 5000))
	if err := f.SaveFile(path); err != nil {
		t.Fatal(err)
	}
	g, err := ole.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	_ = g.AddStream("more", []byte("m"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	before, _ := os.ReadFile(path)
	if err := g.SaveFileContext(ctx, path); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Error("a cancelled save changed the file")
	}
	for range 2 {
		if err := g.SaveFile(path); err != nil {
			t.Fatal(err)
		}
	}
	if data, err := g.ReadFile("keep"); err != nil || len(data) != 5000 {
		t.Error(len(data), err)
	}
}

func FuzzOpen(f *testing.F) {
	seed := ole.New()
	_ = seed.AddStream("a/b", []byte("content"))
	_ = seed.AddStream("big", bytes.Repeat([]byte("x"), 5000))
	var b bytes.Buffer
	_, _ = seed.WriteTo(&b)
	f.Add(b.Bytes())
	lim := diag.Limits{MaxParts: 64, MaxPartSize: 1 << 20, MaxStorageDepth: 8}
	f.Fuzz(func(t *testing.T, data []byte) {
		file, err := ole.OpenBytes(data, ole.WithLimits(lim))
		if err != nil {
			return
		}
		for e := range file.Entries() {
			if !e.Storage {
				_, _ = file.ReadFile(e.Path)
			}
		}
		// A repaired file may hold names that cannot be written again.
		if err := file.SetStorage("/", ole.Metadata{}); err == nil {
			var out bytes.Buffer
			_, _ = file.WriteTo(&out)
		}
	})
}
