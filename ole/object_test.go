package ole_test

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/ole"
)

// pool builds a file holding one object under /Pool.
func pool(t testing.TB, name string) []byte {
	t.Helper()
	f := ole.New()
	class, _ := ole.ParseCLSID("00020820-0000-0000-c000-000000000046")
	for _, err := range []error{
		f.SetStorage("/Pool/_1", ole.Metadata{Class: class}),
		f.AddStream("/Pool/_1/"+name, []byte("x")),
		f.AddStream("/Pool/_1/Sub/Inner", bytes.Repeat([]byte("y"), 5000)),
		f.AddStream("/Pool/note", nil),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	var b bytes.Buffer
	if _, err := f.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestObjectStorage(t *testing.T) {
	f, err := ole.OpenBytes(pool(t, "data"))
	if err != nil {
		t.Fatal(err)
	}
	objects, defects := f.ObjectStorages("Pool")
	if len(objects) != 1 || len(defects) != 0 || objects[0].Name != "_1" {
		t.Fatal(objects, defects)
	}
	if info := objects[0].Info(); info.ProgID != "Excel.Sheet.8" || info.Kind != ole.EmbeddedObject {
		t.Fatal(info)
	}
	copied, err := objects[0].Compound()
	if err != nil {
		t.Fatal(err)
	}
	if b, err := copied.ReadFile("/sub/INNER"); err != nil || len(b) != 5000 || copied.Root().Class != objects[0].ClassID {
		t.Fatal(err, len(b))
	}
	if _, err := f.ObjectStorage("/Pool/note"); !errors.Is(err, diag.ErrInvalid) {
		t.Fatal(err)
	}
	for _, lim := range []diag.Limits{{MaxPartSize: 100}, {MaxTotalSize: 100}} {
		g, err := ole.OpenBytes(pool(t, "data"), ole.WithLimits(lim))
		if err != nil {
			t.Fatal(err)
		}
		if objects, defects := g.ObjectStorages("Pool"); len(objects) != 0 || len(defects) != 1 ||
			defects[0].Kind() != diag.KindLimit || defects[0].Severity != diag.Dropped {
			t.Fatal(objects, defects)
		}
		o, _ := g.ObjectStorage("Pool/_1")
		if _, err := o.Compound(); !errors.Is(err, diag.ErrLimit) {
			t.Fatal(err)
		}
	}
}

// A file may hold names that no new compound file can.
func TestCompoundRefusesBadNames(t *testing.T) {
	file := bytes.Replace(pool(t, "bad?name"), []byte("d\x00?\x00n\x00"), []byte("d\x00!\x00n\x00"), 1)
	f, err := ole.OpenBytes(file)
	if err != nil {
		t.Fatal(err)
	}
	o, err := f.ObjectStorage("Pool/_1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.Compound(); !errors.Is(err, diag.ErrFormat) {
		t.Fatal(err)
	}
}

func ExampleNewEmbedding() {
	object, err := ole.NewEmbedding("notes.txt", []byte("remember"))
	if err != nil {
		panic(err)
	}
	f, err := ole.OpenBytes(object.Data)
	if err != nil {
		panic(err)
	}
	storage, err := f.ObjectStorage("/")
	if err != nil {
		panic(err)
	}
	file, _ := storage.PackagedFile()
	fmt.Println(object.ProgID, storage.Info().Kind, file.Label, string(file.Data))
	// Output: Package package notes.txt remember
}

// FuzzObjects runs the parsers of the streams of an object and the copy of
// every object of a file.
func FuzzObjects(f *testing.F) {
	object, _ := ole.NewEmbedding("a.txt", []byte("a"))
	f.Add(object.Data, []byte{1, 0, 0, 2, 1, 0, 0, 0})
	f.Fuzz(func(t *testing.T, file, stream []byte) {
		built := ole.New()
		for _, name := range []string{"\x01Ole", "\x01CompObj", "\x01Ole10Native", "\x02OlePres000"} {
			_ = built.AddStream(name, stream)
		}
		for _, g := range []*ole.File{built, open(file)} {
			if g == nil {
				continue
			}
			o, err := g.ObjectStorage("/")
			if err != nil {
				t.Fatal(err)
			}
			o.Info()
			o.NativeData()
			o.PackagedFile()
			o.Preview()
			children, _ := g.ObjectStorages("/")
			for _, c := range children {
				_, _ = c.Compound()
			}
		}
	})
}

func open(b []byte) *ole.File {
	f, err := ole.OpenBytes(b, ole.WithLimits(diag.Limits{MaxTotalSize: 1 << 20, MaxPartSize: 1 << 20, MaxParts: 1000}))
	if err != nil {
		return nil
	}
	return f
}
