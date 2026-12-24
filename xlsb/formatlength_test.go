package xlsb_test

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xlsb"
)

// A BrtFmt and a differential format hold a number format code of at most 255
// characters. A longer one, which only an opened file can bring, is left out
// and reported.
func TestLongNumberFormat(t *testing.T) {
	for _, kind := range []string{"cell", "conditional"} {
		for _, length := range []int{255, 256} {
			w, code := longFormat(t, kind, length)
			var out bytes.Buffer
			loss, err := xlsb.Write(&out, w)
			if err != nil {
				t.Fatal(err)
			}
			reported := false
			for _, l := range loss.Losses() {
				reported = reported || l.Code == "xlsb.number-format"
			}
			var units []byte
			for _, u := range utf16.Encode([]rune(code)) {
				units = append(units, byte(u), byte(u>>8))
			}
			fits := length == 255
			written := bytes.Contains(unzip(t, out.Bytes(), "xl/styles.bin"), units)
			if written != fits || reported == fits {
				t.Errorf("%s, %d characters: written %v, losses %v", kind, length, written, loss.Losses())
			}
			if fits {
				continue
			}
			// Nothing may still point at the format left out.
			back, _, err := xlsb.ReadBytes(out.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			var xml bytes.Buffer
			if _, err := back.WriteTo(&xml); err != nil {
				t.Fatal(err)
			}
			if s := unzip(t, xml.Bytes(), "xl/styles.xml"); bytes.Contains(s, []byte(`numFmtId="164"`)) {
				t.Errorf("%s: the format left out is still used: %s", kind, s)
			}
		}
	}
}

// longFormat is a workbook as another program might have written it, with a
// number format code of n characters on a cell or in a conditional format.
func longFormat(t *testing.T, kind string, n int) (*spreadsheet.Workbook, string) {
	t.Helper()
	const short = "0.000000"
	w := spreadsheet.New()
	c := w.SheetAt(0).Cell("A1")
	c.SetNumber(1)
	if kind == "cell" {
		style := c.Style()
		style.NumberFormat = short
		if err := c.SetStyle(style); err != nil {
			t.Fatal(err)
		}
	} else {
		area, err := spreadsheet.ParseRange("A1")
		if err != nil {
			t.Fatal(err)
		}
		err = w.SheetAt(0).AddConditionalFormat([]spreadsheet.Range{area}, spreadsheet.ConditionalRule{
			Type: "expression", Formulas: []string{"TRUE"},
			Style: &spreadsheet.DifferentialStyle{NumberFormat: short}})
		if err != nil {
			t.Fatal(err)
		}
	}
	var in, out bytes.Buffer
	if _, err := w.WriteTo(&in); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(in.Bytes()), int64(in.Len()))
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(&out)
	for _, f := range r.File {
		to, err := z.Create(f.Name)
		if err != nil {
			t.Fatal(err)
		}
		data := bytes.ReplaceAll(unzip(t, in.Bytes(), f.Name), []byte(`"`+short+`"`),
			[]byte(`"0&quot;`+strings.Repeat("a", n-3)+`&quot;"`))
		if _, err := to.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if w, err = spreadsheet.OpenBytes(out.Bytes()); err != nil {
		t.Fatal(err)
	}
	return w, `0"` + strings.Repeat("a", n-3) + `"`
}

func unzip(t *testing.T, file []byte, name string) []byte {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := z.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
