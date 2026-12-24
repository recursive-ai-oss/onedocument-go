package vba

import (
	"bytes"
	"errors"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/ole"
)

// TestModuleExpansion replaces a module of a small project with a source that
// expands seven hundred times ([MS-OVBA] 2.4.1: a literal and one copy token
// make a whole chunk).
func TestModuleExpansion(t *testing.T) {
	p := NewProject("P")
	p.AddModule("M", Standard, "'")
	f, err := ole.OpenBytes(packed(t, p))
	if err != nil {
		t.Fatal(err)
	}
	chunk := []byte{0x03, 0xB0, 0x02, '\'', 0xFC, 0x0F}
	if err := f.SetStream("VBA/M", append([]byte{1}, bytes.Repeat(chunk, 9000)...)); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := f.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenBytes(b.Bytes()); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("%v", err)
	}
	if _, err := OpenBytes(b.Bytes(), WithLimits(diag.Limits{MaxExpansionRatio: 4000})); err != nil {
		t.Errorf("with a higher ratio: %v", err)
	}
}
