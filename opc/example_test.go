package opc_test

import (
	"bytes"
	"fmt"
	"strings"

	"recursiveai.org/go/onedocument/opc"
)

func Example() {
	p := opc.New()
	doc, err := p.Add("/word/document.xml",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml",
		[]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"/>`))
	if err != nil {
		panic(err)
	}
	p.Relationships().Add("http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument", doc)
	var file bytes.Buffer
	if _, err := p.WriteTo(&file); err != nil {
		panic(err)
	}

	q, err := opc.OpenBytes(file.Bytes())
	if err != nil {
		panic(err)
	}
	for part := range q.Parts() {
		fmt.Println(part.Name())
	}
	fmt.Println(q.MainPart().Name(), len(q.Defects()))
	// Output:
	// /word/document.xml
	// /word/document.xml 0
}

func ExamplePackage_WriteFlatTo() {
	p := opc.New()
	if _, err := p.Add("/note.xml", "application/xml", []byte("<note/>")); err != nil {
		panic(err)
	}
	var flat strings.Builder
	if _, err := p.WriteFlatTo(&flat); err != nil {
		panic(err)
	}
	q, err := opc.OpenBytes([]byte(flat.String()))
	if err != nil {
		panic(err)
	}
	fmt.Println(q.Flat(), q.Part("/note.xml").ContentType())
	// Output: true application/xml
}
