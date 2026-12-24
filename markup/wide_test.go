package markup

import (
	"strings"
	"testing"
)

func TestChildOfAWideParent(t *testing.T) {
	const ns = "urn:example"
	d, err := Parse([]byte(`<p xmlns="` + ns + `" xmlns:o="urn:other">` + strings.Repeat(`<r/>`, 1000) + `<o:x/><x n="1"/><x n="2"/></p>`))
	if err != nil {
		t.Fatal(err)
	}
	p := d.Root()
	if !p.Child(ns, "absent").IsZero() {
		t.Error("found an absent child")
	}
	// The lookup indexed the children, so the next one does not walk them.
	if _, ok := d.indexes.Load(p.i); !ok {
		t.Fatal("the children were not indexed")
	}
	if v, _ := p.Child(ns, "x").Attr("", "n"); v != "1" {
		t.Errorf("the first x has n=%q", v)
	}
	if err := p.Child(ns, "x").Remove(); err != nil {
		t.Fatal(err)
	}
	if v, _ := p.Child(ns, "x").Attr("", "n"); v != "2" {
		t.Errorf("after removing the first x: n=%q", v)
	}
	if _, err := p.AppendXML(`<absent/>`); err != nil {
		t.Fatal(err)
	}
	if p.Child(ns, "absent").IsZero() {
		t.Error("an added child is not found")
	}
}
