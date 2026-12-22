package odt_test

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/odt"
)

func hello() *document.Document {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		log.Fatal(err)
	}
	p, _ := body.Paragraph(0)
	if err := p.SetText("Hello"); err != nil {
		log.Fatal(err)
	}
	return d
}

func Example() {
	var file bytes.Buffer
	if _, err := odt.Write(&file, hello()); err != nil {
		log.Fatal(err)
	}
	d, losses, err := odt.ReadBytes(file.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	text, err := d.ExtractText()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%q %v\n", text, losses.Lossless())
	// Output: "Hello\n" true
}

func ExampleWriteFile() {
	dir, err := os.MkdirTemp("", "odt")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	name := filepath.Join(dir, "letter.ott")
	if _, err := odt.WriteFile(name, hello()); err != nil {
		log.Fatal(err)
	}
	d, _, err := odt.ReadFile(name)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(d.Format())
	// Output: dotx
}

func ExampleExport() {
	p, _, err := odt.Export(hello(), odt.WithFormat(format.ODT))
	if err != nil {
		log.Fatal(err)
	}
	if err := p.Set("notes.txt", "text/plain", []byte("added by hand")); err != nil {
		log.Fatal(err)
	}
	fmt.Println(p.MediaType() == odf.MediaText, p.Has("notes.txt"))
	// Output: true true
}

func ExampleConvert() {
	p, err := odf.OpenFile("../../officecrypt/testdata/aes.odt", odf.WithPassword("test-password"))
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()
	d, _, err := odt.Convert(p)
	if err != nil {
		log.Fatal(err)
	}
	body, err := d.Body()
	if err != nil {
		log.Fatal(err)
	}
	first, _ := body.Paragraph(0)
	line, _, _ := strings.Cut(first.Text(), "\n")
	fmt.Println(line)
	// Output: Hello from an encrypted document.
}
