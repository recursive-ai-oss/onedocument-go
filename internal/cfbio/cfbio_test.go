package cfbio

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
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

func build(t testing.TB, items []Item, shift uint) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := write(&b, items, shift); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func open(b []byte, lim diag.Limits) (*Reader, error) {
	return NewReader(bytes.NewReader(b), int64(len(b)), lim)
}

func TestRoundTrip(t *testing.T) {
	for _, shift := range []uint{9, 12} {
		files, items := sample()
		data := build(t, items, shift)
		if !bytes.Equal(data, build(t, items, shift)) {
			t.Error("output is not deterministic")
		}
		if len(data)%(1<<shift) != 0 {
			t.Error("length is not a whole number of sectors")
		}
		f, err := open(data, diag.Limits{})
		if err != nil {
			t.Fatal(err)
		}
		for name, want := range files {
			got, err := f.ReadFile(name)
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("shift %d, %q: %d bytes, %v; want %d", shift, name, len(got), err, len(want))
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
}

// A file whose table needs more sectors than the header lists uses the DIFAT.
func TestDIFAT(t *testing.T) {
	want := pattern(8<<20, 9)
	f, err := open(build(t, []Item{Bytes("Big", want), Bytes("Small", []byte("x"))}, 9), diag.Limits{})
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
	data := build(t, items, 9)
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
	for _, n := range []int{0, 100, 512, 1024, len(data) / 2, len(data) - 1024} {
		if err := read(data[:n], diag.Limits{}); !errors.Is(err, diag.ErrFormat) {
			t.Errorf("cut to %d bytes: %v", n, err)
		}
	}

	// The second sector of the Workbook chain points back to the first.
	f, _ := open(data, diag.Limits{})
	nd, _ := f.find("Workbook")
	looped := bytes.Clone(data)
	le.PutUint32(looped[512+4*(nd.start+1):], nd.start)
	if err := read(looped, diag.Limits{}); !errors.Is(err, diag.ErrFormat) {
		t.Error("looping chain:", err)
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
		"short":           {{Path: "a", Size: 2, Content: func(io.Writer) error { return nil }}},
		"long":            {{Path: "a", Size: 1, Content: Bytes("a", []byte("ab")).Content}},
		"too large":       {{Path: "a", Size: 1 << 31}},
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
	for _, shift := range []uint{9, 12} {
		var b bytes.Buffer
		write(&b, items, shift)
		f.Add(b.Bytes())
	}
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
