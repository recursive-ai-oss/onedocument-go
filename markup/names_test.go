package markup

import (
	"fmt"
	"strings"
	"testing"
)

// One written name may stand for different things: the namespace is that of
// the declaration in scope, however names are stored.
func TestSameNameInTwoNamespaces(t *testing.T) {
	d, err := Parse([]byte(`<p:a xmlns:p="u1"><p:b/><p:b xmlns:p="u2"/><p:b xmlns:p="u3"/><p:b xmlns:p="u2"/><p:b/></p:a>`))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for c := range d.Root().Elements() {
		got = append(got, c.QName()+"="+c.Name().Space+c.Prefix()+c.LocalName())
	}
	if s := strings.Join(got, " "); s != "p:b=u1pb p:b=u2pb p:b=u3pb p:b=u2pb p:b=u1pb" {
		t.Error(s)
	}
}

func TestMayContain(t *testing.T) {
	d, err := Parse([]byte(`<a><w:b xmlns:w="u"/></a>`))
	if err != nil {
		t.Fatal(err)
	}
	if !d.MayContain("a") || !d.MayContain("b") || d.MayContain("c") || d.MayContain("w:b") {
		t.Error("wrong answer for the parsed names")
	}
	if _, err := d.Root().AppendXML("<c/>"); err != nil {
		t.Fatal(err)
	}
	if !d.MayContain("c") {
		t.Error("an appended element is not known")
	}
}

// Past the size of the shared table, names are still read correctly.
func TestVeryManyNames(t *testing.T) {
	var b strings.Builder
	b.WriteString("<r>")
	for i := range maxSharedNames + 100 {
		fmt.Fprintf(&b, "<n%d/>", i)
	}
	fmt.Fprintf(&b, "<n1/><n%d/></r>", maxSharedNames+50)
	d, err := Parse([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	last := d.Root().LastChild()
	if got := last.QName() + " " + last.Prev().QName(); got != fmt.Sprintf("n%d n1", maxSharedNames+50) {
		t.Error(got)
	}
	if !d.MayContain("absent") {
		t.Error("so many names must not be searched")
	}
}

// The tree and the names of an ordinary part are read without allocating.
func TestNamesDoNotAllocate(t *testing.T) {
	d, err := Parse([]byte(`<w:a xmlns:w="u"><w:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb/></w:a>`))
	if err != nil {
		t.Fatal(err)
	}
	if n := testing.AllocsPerRun(20, func() {
		c := d.Root().FirstElement()
		if c.LocalName() == "" || c.Prefix() != "w" || c.Name().Local == "" || c.QName() == "" {
			t.Fail()
		}
	}); n != 0 {
		t.Errorf("%v allocations", n)
	}
}

// A part is read in one buffer of its own size, not of the largest.
func TestReaderOfShortSource(t *testing.T) {
	src := `<a>` + strings.Repeat("<b/>", 40) + `</a>`
	r := NewReader(strings.NewReader(src))
	if _, err := r.Next(); err != nil {
		t.Fatal(err)
	}
	if len(r.buf) != 512 {
		t.Errorf("a buffer of %d bytes", len(r.buf))
	}
}
