package officeart_test

import (
	"testing"

	"recursiveai.org/go/onedocument/officeart"
)

func TestNames(t *testing.T) {
	for id, want := range map[uint16]string{4: "rotation", 0x181: "fillColor", 0x380: "wzName", 0xFFF: ""} {
		if got := (officeart.Property{ID: id}).Name(); got != want {
			t.Errorf("%#x: %q", id, got)
		}
	}
	if got := (officeart.Record{Type: 0xF00B}).Name(); got != "OfficeArtFOPT" {
		t.Error(got)
	}
}
