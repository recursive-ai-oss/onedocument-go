package document_test

import (
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/mailmerge"
	"recursiveai.org/go/onedocument/template"
	"recursiveai.org/go/onedocument/textops"
)

// A built-in style needs no preparation, and a hit of Find says where to edit.
func ExampleDocument_Find() {
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("Quarterly report")
	if err := p.SetStyle("heading 1"); err != nil {
		fmt.Println(err)
	}
	hits, _ := d.Find(textops.Query{Find: "report"})
	for _, h := range hits {
		if _, err := d.AddBookmark("found", h.From, h.To); err != nil {
			fmt.Println(err)
		}
		b, _ := d.Bookmark("found")
		fmt.Println(h.Text, p.StyleID(), b.Text())
	}
	// Output:
	// report Heading1 report
}

func TestSetStyleAddsBuiltIns(t *testing.T) {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	p, err := body.AddParagraph("é text")
	if err != nil {
		t.Fatal(err)
	}
	run, err := p.AddRun(" more")
	if err != nil {
		t.Fatal(err)
	}
	table, err := body.AddTable([][]string{{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	for name, set := range map[string]func(string) error{"Title": p.SetStyle, "Hyperlink": run.SetStyle, "Table Grid": table.SetStyle} {
		if err := set(name); err != nil {
			t.Error(name, err)
		}
		if err := set("No Such Style"); err == nil {
			t.Error(name, "an unknown style was taken")
		}
	}
	// A built-in style of another type is not this one.
	if err := p.SetStyle("Table Grid"); err == nil {
		t.Error("a table style was set on a paragraph")
	}
}

// The data of an XML document is one type for controls, templates and merges.
func TestXMLType(t *testing.T) {
	data, err := document.XML([]byte("<a><b>1</b></a>"))
	if err != nil {
		t.Fatal(err)
	}
	var fromTemplate template.Data = data
	var fromMerge mailmerge.Data = fromTemplate
	_ = fromMerge
}
