package pptbin_test

import (
	"strings"
	"testing"
)

func TestSlidesOfSharedData(t *testing.T) {
	// Twenty entries of the slide list name the one long slide.
	d := deck{slides: [][]byte{drawing(textBox(2, strings.Repeat("word ", 2000)))}, sharing: 20}
	p, _ := read(t, d.bytes())
	if got := slideText(t, p); len(got) != 1 {
		t.Errorf("%d slides", len(got))
	}
	found := false
	for _, f := range p.Defects() {
		found = found || f.Code == "ppt.shared-object"
	}
	if !found {
		t.Errorf("defects %v", p.Defects())
	}
}
