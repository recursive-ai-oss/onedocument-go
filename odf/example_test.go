package odf_test

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"recursiveai.org/go/onedocument/odf"
)

func Example() {
	p, err := odf.New(odf.MediaText)
	if err != nil {
		log.Fatal(err)
	}
	body, err := p.Body()
	if err != nil {
		log.Fatal(err)
	}
	if _, err := body.AppendXML(`<text:p xmlns:text="` + odf.NSText + `">Hello</text:p>`); err != nil {
		log.Fatal(err)
	}
	if err := p.SetMetadata(odf.Metadata{Title: "Greeting"}); err != nil {
		log.Fatal(err)
	}
	var file bytes.Buffer
	if _, err := p.WriteTo(&file); err != nil {
		log.Fatal(err)
	}

	again, err := odf.OpenBytes(file.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	meta, err := again.Metadata()
	if err != nil {
		log.Fatal(err)
	}
	content, err := again.Body()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(again.MediaType())
	fmt.Println(meta.Title, content.Text())
	// Output:
	// application/vnd.oasis.opendocument.text
	// Greeting Hello
}

func ExampleOpenFile() {
	p, err := odf.OpenFile("../officecrypt/testdata/argon2.odt", odf.WithPassword("test-password"))
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()
	fmt.Println(p.MediaType(), p.Encrypted())
	// Output: application/vnd.oasis.opendocument.text true
}

func ExamplePackage_SetPassword() {
	p, err := odf.New(odf.MediaText)
	if err != nil {
		log.Fatal(err)
	}
	if err := p.SetPassword("secret"); err != nil {
		log.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "odf")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	name := filepath.Join(dir, "secret.odt")
	if err := p.SaveFile(name); err != nil {
		log.Fatal(err)
	}
	again, err := odf.OpenFile(name, odf.WithPassword("secret"))
	if err != nil {
		log.Fatal(err)
	}
	defer again.Close()
	fmt.Println(again.Encrypted())
	if err := again.RemoveEncryption(); err != nil {
		log.Fatal(err)
	}
	fmt.Println(again.Encrypted())
	// Output:
	// true
	// false
}

func ExampleStyleSet_Property() {
	p, err := odf.OpenBytes([]byte(`<office:document xmlns:office="` + odf.NSOffice + `" xmlns:style="` + odf.NSStyle +
		`" xmlns:fo="` + odf.NSFO + `" office:mimetype="` + odf.MediaText + `"><office:styles>` +
		`<style:style style:name="Base" style:family="paragraph"><style:text-properties fo:font-size="12pt"/></style:style>` +
		`<style:style style:name="Note" style:family="paragraph" style:parent-style-name="Base"/>` +
		`</office:styles></office:document>`))
	if err != nil {
		log.Fatal(err)
	}
	styles, err := p.Styles()
	if err != nil {
		log.Fatal(err)
	}
	note, _ := styles.Find("paragraph", "Note")
	size, _ := styles.Property(note, "text-properties", odf.NSFO, "font-size")
	fmt.Println(size)
	// Output: 12pt
}

func ExampleParseLength() {
	points, ok := odf.ParseLength("2.54cm")
	fmt.Printf("%.0f %v\n", points, ok)
	// Output: 72 true
}

func ExampleEncodeName() {
	fmt.Println(odf.EncodeName("Heading 1"))
	fmt.Println(odf.DecodeName("Heading_20_1"))
	// Output:
	// Heading_20_1
	// Heading 1
}
