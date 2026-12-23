package xlsb_test

import (
	"archive/zip"
	"bytes"
	"io"
	"testing"

	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xlsb"
)

// The number format of a differential format is a count and the characters,
// with nothing between them.
func TestConditionalNumberFormat(t *testing.T) {
	w := spreadsheet.New()
	area, err := spreadsheet.ParseRange("A1")
	if err != nil {
		t.Fatal(err)
	}
	err = w.SheetAt(0).AddConditionalFormat([]spreadsheet.Range{area}, spreadsheet.ConditionalRule{
		Type: "expression", Formulas: []string{"TRUE"},
		Style: &spreadsheet.DifferentialStyle{NumberFormat: "0.000"}})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := xlsb.Write(&out, w); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	styles, err := z.Open("xl/styles.bin")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(styles)
	if err != nil {
		t.Fatal(err)
	}
	// XFProp 0x26: its kind, its size, the count, the characters.
	if want := []byte("\x26\x00\x10\x00\x05\x000\x00.\x000\x000\x000\x00"); !bytes.Contains(data, want) {
		t.Errorf("styles.bin lacks % x", want)
	}
	r, _, err := xlsb.ReadBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	rules := r.SheetAt(0).ConditionalFormats()
	if len(rules) != 1 || rules[0].Rules[0].Style == nil || rules[0].Rules[0].Style.NumberFormat != "0.000" {
		t.Errorf("read back %+v", rules)
	}
}
