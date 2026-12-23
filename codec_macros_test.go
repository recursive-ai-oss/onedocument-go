package onedocument_test

import (
	"bytes"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// A binary workbook with macros keeps them as .xlsm and leaves them out as
// .xlsx, reporting the loss.
func TestConvertBinaryWorkbookWithMacros(t *testing.T) {
	// The workbook stream of an empty BIFF8 workbook with one sheet, S.
	bof := func(kind byte) []byte { return append([]byte{9, 8, 16, 0, 0, 6, kind, 0}, make([]byte, 12)...) }
	bound := []byte{0x85, 0, 9, 0, 0, 0, 0, 0, 0, 0, 1, 0, 'S'}
	book := append(bof(5), bound...)
	book = append(book, 10, 0, 0, 0)
	book[len(bof(5))+4] = byte(len(book))
	book = append(append(book, bof(0x10)...), 10, 0, 0, 0)
	f := ole.New()
	for path, b := range map[string][]byte{"/Workbook": book, "/_VBA_PROJECT_CUR/PROJECT": []byte("x"),
		"/_VBA_PROJECT_CUR/VBA/dir": []byte("d")} {
		if err := f.SetStream(path, b); err != nil {
			t.Fatal(err)
		}
	}
	var in bytes.Buffer
	if _, err := f.WriteTo(&in); err != nil {
		t.Fatal(err)
	}
	d, err := onedocument.OpenBytes(in.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		format format.Format
		macros bool
	}{{"a.xlsx", format.XLSX, false}, {"a.xlsm", format.XLSM, true}} {
		path := filepath.Join(t.TempDir(), c.name)
		if _, err := d.SaveFile(path); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		w, err := spreadsheet.OpenFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if w.Format() != c.format || (w.Package().Part("/xl/vbaProject.bin") != nil) != c.macros {
			t.Errorf("%s: format %v", c.name, w.Format())
		}
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	}
}
