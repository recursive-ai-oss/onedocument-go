package opc_test

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/opc"
)

func ExamplePackage_Prune() {
	p := opc.New()
	used, _ := p.Add("/word/document.xml", "application/xml", []byte("<a/>"))
	p.Add("/word/unused.xml", "application/xml", []byte("<b/>"))
	p.Relationships().Add("urn:main", used)
	fmt.Println(p.Prune())
	// Output:
	// [/word/unused.xml] <nil>
}

func TestPruneKeepsEverythingWhenARelationshipIsLost(t *testing.T) {
	flat := opc.New()
	part, _ := flat.Add("/a.xml", "application/xml", []byte("<a/>"))
	flat.Relationships().Add("urn:main", part)
	var w bytes.Buffer
	if _, err := flat.WriteFlatTo(&w); err != nil {
		t.Fatal(err)
	}
	damaged := bytes.Replace(w.Bytes(), []byte(`Id="`), []byte(`No="`), 1)
	if bytes.Equal(damaged, w.Bytes()) {
		t.Fatalf("nothing damaged: %s", damaged)
	}
	q, err := opc.OpenBytes(damaged)
	if err != nil {
		t.Fatal(err)
	}
	if removed, err := q.Prune(); !errors.Is(err, diag.ErrFormat) || removed != nil || q.Part("/a.xml") == nil {
		t.Errorf("Prune = %v, %v", removed, err)
	}
}

func TestPartModified(t *testing.T) {
	p := opc.New()
	part, _ := p.Add("/a.xml", "application/xml", []byte("<a/>"))
	var b bytes.Buffer
	if _, err := p.WriteTo(&b); err != nil || !part.Modified() {
		t.Fatal(err)
	}
	q, err := opc.OpenBytes(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if q.Part("/a.xml").Modified() {
		t.Error("an unread part is modified")
	}
	q.Part("/a.xml").SetData(nil)
	if !q.Part("/a.xml").Modified() {
		t.Error("a replaced part is not modified")
	}
}
