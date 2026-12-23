package onedocument_test

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
)

func authored() []byte {
	d := document.New()
	p, err := d.Properties()
	if err != nil {
		panic(err)
	}
	if err := p.Set(docprops.Creator, "Ada"); err != nil {
		panic(err)
	}
	var b bytes.Buffer
	if _, err := d.WriteTo(&b); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func ExampleFile_People() {
	f, err := onedocument.OpenBytes(authored())
	if err != nil {
		panic(err)
	}
	for _, p := range f.People() {
		fmt.Println(p.Role, p.Name)
	}
	// Output: author Ada
}

func ExampleFile_FormatFor() {
	f, err := onedocument.OpenBytes(authored())
	if err != nil {
		panic(err)
	}
	to, err := f.FormatFor("report.odt")
	fmt.Println(to, err)
	// Output: odt <nil>
}

func TestFormatFor(t *testing.T) {
	f, err := onedocument.OpenBytes(authored())
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]format.Format{"a": format.DOCX, "a.xml": format.FlatDOCX, "a.RTF": format.RTF} {
		if got, err := f.FormatFor(name); err != nil || got != want {
			t.Errorf("FormatFor(%q) = %v, %v; want %v", name, got, err, want)
		}
	}
	if _, err := f.FormatFor("a.zzz"); err == nil {
		t.Error("an unknown extension is accepted")
	}
	if !slices.Contains(f.People(), onedocument.Person{Role: "author", Name: "Ada"}) {
		t.Error(f.People())
	}
}
