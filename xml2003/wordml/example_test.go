package wordml_test

import (
	"fmt"
	"strings"

	"recursiveai.org/go/onedocument/xml2003/wordml"
)

func ExampleReadBytes() {
	file := []byte(`<?xml version="1.0"?><?mso-application progid="Word.Document"?>
<w:wordDocument xmlns:w="http://schemas.microsoft.com/office/word/2003/wordml">
  <w:body><w:p><w:r><w:t>Hello from 2003.</w:t></w:r></w:p></w:body>
</w:wordDocument>`)
	doc, loss, err := wordml.ReadBytes(file)
	if err != nil {
		fmt.Println(err)
		return
	}
	text, err := doc.ExtractText()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(strings.TrimSpace(text))
	fmt.Println("lossless:", loss.Lossless())
	// Output:
	// Hello from 2003.
	// lossless: true
}
