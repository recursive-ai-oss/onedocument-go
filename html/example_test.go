package html_test

import (
	"bytes"
	"fmt"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/html"
	"recursiveai.org/go/onedocument/html/htmldoc"
)

func ExampleFragment() {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		fmt.Println(err)
		return
	}
	if _, err := body.AddParagraph("Fish & chips"); err != nil {
		fmt.Println(err)
		return
	}
	var page bytes.Buffer
	if _, err := htmldoc.Write(&page, d, html.Fragment()); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(bytes.Contains(page.Bytes(), []byte("Fish &amp; chips")), bytes.Contains(page.Bytes(), []byte("<html")))
	// Output: true false
}
