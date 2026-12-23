package htmldoc_test

import (
	"fmt"
	"os"
	"strings"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/html"
	"recursiveai.org/go/onedocument/html/htmldoc"
)

func ExampleParse() {
	file, err := htmldoc.Parse([]byte(`<h1>Plan</h1><p>Ship <b>it</b>.</p><script>alert(1)</script>`))
	if err != nil {
		panic(err)
	}
	var b strings.Builder
	if _, err := htmldoc.Write(&b, file.Document, html.Fragment()); err != nil {
		panic(err)
	}
	fmt.Println(strings.Contains(b.String(), "<strong>it</strong>"), strings.Contains(b.String(), "alert"))
	// Output: true false
}

func ExampleParseString() {
	file, err := htmldoc.ParseString("<p>café</p>")
	if err != nil {
		panic(err)
	}
	if err := file.Document.WriteText(os.Stdout); err != nil {
		panic(err)
	}
	// Output: café
}

func ExampleWrite() {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		panic(err)
	}
	if _, err := body.AddParagraph("1 < 2"); err != nil {
		panic(err)
	}
	var b strings.Builder
	if _, err := htmldoc.Write(&b, d, html.Fragment()); err != nil {
		panic(err)
	}
	fmt.Println(strings.Contains(b.String(), "1 &lt; 2"))
	// Output: true
}
