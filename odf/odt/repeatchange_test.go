package odt_test

import (
	"bytes"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/odf/odt"
)

// TestDeletionMarkedOften marks one deleted region at many places: its content
// is written once, not once for each.
func TestDeletionMarkedOften(t *testing.T) {
	changes := `<text:tracked-changes><text:changed-region text:id="c1"><text:deletion>` +
		strings.Repeat(`<text:p>gone</text:p>`, 100) + `</text:deletion></text:changed-region></text:tracked-changes>`
	b := flat("", changes+strings.Repeat(`<text:change text:change-id="c1"/>`, 100)+
		`<text:p>`+strings.Repeat(`<text:change text:change-id="c1"/>`, 100)+`kept</text:p>`)
	d, _, err := odt.ReadBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := d.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	if n := out.Len(); n > 20_000 {
		t.Errorf("%d bytes", n)
	}
	if len(d.Defects()) == 0 {
		t.Error("no defect")
	}
}
