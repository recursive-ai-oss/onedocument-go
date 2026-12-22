package document_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/document"
)

func ExampleParagraph_ItemsWithDeletions() {
	d := document.New()
	body, _ := d.Body()
	p, _ := body.Paragraph(0)
	p.SetText("kept dropped")
	tracker, _ := d.Track("Ann")
	tracker.DeleteText(p, 5, 7)
	var plain, all string
	for _, item := range p.Items() {
		plain += item.Text
	}
	for _, item := range p.ItemsWithDeletions() {
		all += item.Text
	}
	fmt.Printf("%q\n%q\n", plain, all)
	// Output:
	// "kept "
	// "kept dropped"
}
