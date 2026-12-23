package layout

import (
	"slices"
	"testing"
)

// Of the fonts of a machine the common Latin ones stand in first; the first of
// those found may be made for another script.
func TestLatinFirst(t *testing.T) {
	var entries []*fontEntry
	for _, family := range []string{"Some Script", "DejaVu Sans", "Another", "Liberation Sans"} {
		entries = append(entries, &fontEntry{family: family})
	}
	latinFirst(entries)
	var got []string
	for _, e := range entries {
		got = append(got, e.family)
	}
	if want := []string{"Liberation Sans", "DejaVu Sans", "Some Script", "Another"}; !slices.Equal(got, want) {
		t.Error(got)
	}
}
