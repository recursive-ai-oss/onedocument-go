package markup_test

import (
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/markup"
)

func ExampleNode_LookupPrefix() {
	d, _ := markup.Parse([]byte(`<w:document xmlns:w="http://purl.oclc.org/ooxml/wordprocessingml/main"/>`))
	fmt.Println(d.Root().LookupPrefix("http://schemas.openxmlformats.org/wordprocessingml/2006/main"))
	// Output: w true
}

func TestLookupPrefix(t *testing.T) {
	d, err := markup.Parse([]byte(`<a xmlns="urn:a" xmlns:p="urn:p"><b xmlns:p="urn:other" xmlns:q="urn:p"><c xmlns="urn:c"/></b></a>`))
	if err != nil {
		t.Fatal(err)
	}
	c := d.Root().FirstElement().FirstElement()
	for _, test := range []struct {
		space, prefix string
		ok            bool
	}{
		{"urn:c", "", true},
		{"urn:p", "q", true}, // p is rebound nearer
		{"urn:other", "p", true},
		{"urn:a", "", false}, // the default is rebound
		{markup.XMLNamespace, "xml", true},
		{"urn:none", "", false},
	} {
		if prefix, ok := c.LookupPrefix(test.space); prefix != test.prefix || ok != test.ok {
			t.Errorf("%s: %q, %v", test.space, prefix, ok)
		}
	}
	if _, ok := (markup.Node{}).LookupPrefix("urn:a"); ok {
		t.Error("the zero Node has a prefix")
	}
}
