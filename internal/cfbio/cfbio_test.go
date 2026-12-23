package cfbio

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
)

func pattern(n, seed int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*31 + i>>8 + seed)
	}
	return b
}

func sample() (map[string][]byte, []Item) {
	files := map[string][]byte{
		"\x05SummaryInformation":     pattern(200, 1),
		"Workbook":                   pattern(100_000, 2),
		"a/b/c/Deep":                 pattern(4095, 3),
		"a/b/c/AtCutoff":             pattern(4096, 4),
		"a/Empty":                    nil,
		"\x06DataSpaces/\x06Primary": pattern(65, 5),
	}
	for i := range 40 {
		files[fmt.Sprintf("many/s%d", i)] = pattern(i*7, i)
	}
	var items []Item
	for _, name := range []string{"\x05SummaryInformation", "Workbook", "a/b/c/Deep", "a/b/c/AtCutoff", "a/Empty", "\x06DataSpaces/\x06Primary"} {
		items = append(items, Bytes(name, files[name]))
	}
	for i := range 40 {
		name := fmt.Sprintf("many/s%d", i)
		items = append(items, Bytes(name, files[name]))
	}
	items = append(items, Item{Path: "a", Storage: true, CLSID: [16]byte{1, 2, 3}}, Item{Path: "none", Storage: true})
	return files, items
}

func build(t testing.TB, items []Item) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := Write(&b, items); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func open(b []byte, lim diag.Limits) (*Reader, error) {
	return NewReader(bytes.NewReader(b), int64(len(b)), lim)
}

func TestRoundTrip(t *testing.T) {
	files, items := sample()
	data := build(t, items)
	if !bytes.Equal(data, build(t, items)) {
		t.Error("output is not deterministic")
	}
	f, err := open(data, diag.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range files {
		got, err := f.ReadFile(name)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%q: %d bytes, %v; want %d", name, len(got), err, len(want))
		}
	}
	s, err := f.Open("WORKBOOK")
	if err != nil {
		t.Fatal(err)
	}
	part := make([]byte, 9000)
	if _, err := s.ReadAt(part, 511); err != nil || !bytes.Equal(part, files["Workbook"][511:9511]) {
		t.Error("random access differs", err)
	}
	if n, err := s.ReadAt(part, s.Size()-1); n != 1 || err != io.EOF {
		t.Error("read at the end:", n, err)
	}
	if e, ok := f.Stat("a"); !ok || !e.Storage || e.CLSID != [16]byte{1, 2, 3} {
		t.Error("storage a:", e, ok)
	}
	if got := len(f.List("many")); got != 40 {
		t.Error("children of many:", got)
	}
	if _, err := f.Open("a/b"); !errors.Is(err, fs.ErrNotExist) {
		t.Error("opening a storage:", err)
	}
}

func TestDIFAT(t *testing.T) {
	want := pattern(8<<20, 9)
	f, err := open(build(t, []Item{Bytes("Big", want), Bytes("Small", []byte("x"))}), diag.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.ReadFile("Big")
	if err != nil || !bytes.Equal(got, want) {
		t.Fatal("stream differs", err)
	}
}

func TestDamage(t *testing.T) {
	files, items := sample()
	data := build(t, items)
	read := func(b []byte, lim diag.Limits) error {
		f, err := open(b, lim)
		if err != nil {
			return err
		}
		for name := range files {
			if _, err := f.ReadFile(name); err != nil {
				return err
			}
		}
		return nil
	}
	for _, n := range []int{0, 100, 512} {
		if err := read(data[:n], diag.Limits{}); !errors.Is(err, diag.ErrFormat) {
			t.Errorf("cut to %d bytes: %v", n, err)
		}
	}
	if f, err := open(data, diag.Limits{}); err != nil || len(f.Defects()) != 0 {
		t.Error("a sound file:", err, f.Defects())
	}
	// A header field that is wrong is read past and reported.
	bad := bytes.Clone(data)
	bad[28] = 0 // the byte order mark
	if f, err := open(bad, diag.Limits{}); err != nil {
		t.Error("recovery:", err)
	} else if d := f.Defects(); len(d) == 0 || d[0].Code != "packaging.compound-damaged" {
		t.Error("defects:", d)
	} else if b, err := f.ReadFile("Workbook"); err != nil || !bytes.Equal(b, files["Workbook"]) {
		t.Error("recovered stream differs:", err)
	}

	var le2 *diag.LimitError
	if err := read(data, diag.Limits{MaxParts: 10}); !errors.As(err, &le2) || le2.Limit != "MaxParts" {
		t.Error("MaxParts:", err)
	}
	if err := read(data, diag.Limits{MaxPartSize: 1000}); !errors.As(err, &le2) || le2.Limit != "MaxPartSize" {
		t.Error("MaxPartSize:", err)
	}
}

func TestWriteErrors(t *testing.T) {
	for name, items := range map[string][]Item{
		"long name":       {Bytes("abcdefghijklmnopqrstuvwxyz123456", nil)},
		"reserved":        {Bytes("a:b", nil)},
		"twice":           {Bytes("a", nil), Bytes("A", nil)},
		"stream as dir":   {Bytes("a", nil), Bytes("a/b", nil)},
		"short":           {{Path: "a", Size: 2, Content: bytes.NewReader([]byte("a"))}},
		"too large":       {{Path: "a", Size: 1<<31 + 1, Content: bytes.NewReader(nil)}},
		"missing content": {{Path: "a", Size: 1}},
	} {
		if err := Write(io.Discard, items); err == nil {
			t.Error(name, "was written")
		}
	}
}

func FuzzReader(f *testing.F) {
	_, items := sample()
	items[1] = Bytes("Workbook", pattern(5000, 2))
	f.Add(build(f, items))
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := open(data, diag.Limits{MaxParts: 200})
		if err != nil {
			return
		}
		var walk func(path string, depth int)
		walk = func(path string, depth int) {
			for _, e := range r.List(path) {
				p := path + e.Name
				if e.Storage {
					if depth < 8 {
						walk(p+"/", depth+1)
					}
					continue
				}
				if s, err := r.Open(p); err == nil && s.Size() <= 1<<20 {
					io.Copy(io.Discard, s)
				}
			}
		}
		walk("", 0)
	})
}

// An entry that no sibling or child link reaches is in no storage ([MS-CFB]
// 2.6.4): the file reads, and says that it was left out.
func TestUnreachableEntry(t *testing.T) {
	var b bytes.Buffer
	if err := Write(&b, []Item{Bytes("Big", make([]byte, 6000)), Bytes("small", []byte("small"))}); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	// "Big" hangs on the left link of "small" (2.6.1, at offset 68).
	at := bytes.Index(data, []byte("s\x00m\x00a\x00l\x00l\x00"))
	copy(data[at+68:], []byte{0xff, 0xff, 0xff, 0xff})
	f, err := NewReader(bytes.NewReader(data), int64(len(data)), diag.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.Stat("Big"); ok {
		t.Error("the entry is listed")
	}
	if d := f.Defects(); len(d) != 1 || d[0].Severity != diag.Dropped || d[0].Location.Part != "Big" {
		t.Errorf("defects = %v", d)
	}
}

// Produced streams are written in the order of their items, and an error of one
// is returned as it is.
func TestWriteFuncs(t *testing.T) {
	var order []string
	item := func(name string, err error) Item {
		return Item{Path: name, Size: 5000, Write: func(w io.Writer) error {
			order = append(order, name)
			if err != nil {
				return err
			}
			_, werr := w.Write(make([]byte, 5000))
			return werr
		}}
	}
	var b bytes.Buffer
	if err := Write(&b, []Item{item("second in the tree", nil), item("a", nil)}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, ",") != "second in the tree,a" {
		t.Errorf("order = %q", order)
	}
	failed := errors.New("failed")
	if err := Write(io.Discard, []Item{item("a", failed)}); err != failed {
		t.Errorf("err = %v", err)
	}
}
