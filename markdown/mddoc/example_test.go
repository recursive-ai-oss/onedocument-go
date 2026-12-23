package mddoc_test

import (
	"os"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/markdown/mddoc"
)

func ExampleParse() {
	file, err := mddoc.Parse([]byte("Some *text*."))
	if err != nil {
		panic(err)
	}
	if err := file.Document.WriteText(os.Stdout); err != nil {
		panic(err)
	}
	// Output: Some text.
}

func ExampleWrite() {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		panic(err)
	}
	if _, err := body.AddParagraph("# costs $5 [net]"); err != nil {
		panic(err)
	}
	if _, err := mddoc.Write(os.Stdout, d); err != nil {
		panic(err)
	}
	// Output: \# costs \$5 \[net]
}
