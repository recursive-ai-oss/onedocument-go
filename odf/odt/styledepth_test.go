package odt_test

import (
	"io"
	"strconv"
	"testing"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/odf/odt"
)

// The properties of a style are read once, not once for every style based on
// it.
func TestStylesBasedOnEachOtherAreReadOnce(t *testing.T) {
	const styles = 300
	d := document.New()
	base := ""
	for i := range styles {
		id := "s" + strconv.Itoa(i)
		def := document.StyleDefinition{ID: id, Type: document.ParagraphStyle, BasedOn: base}
		if _, err := d.Styles().Add(def); err != nil {
			t.Fatal(err)
		}
		base = id
	}
	allocations := testing.AllocsPerRun(1, func() {
		if _, err := odt.Write(io.Discard, d); err != nil {
			t.Fatal(err)
		}
	})
	t.Log(allocations)
	if allocations > 80*styles {
		t.Errorf("%.0f allocations for %d styles", allocations, styles)
	}
}
