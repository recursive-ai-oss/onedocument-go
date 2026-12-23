package document_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
)

func ExampleStory_AddStyledParagraph() {
	body, err := document.New().Body()
	if err != nil {
		panic(err)
	}
	heading, err := body.AddStyledParagraph("Summary", "Heading 1")
	fmt.Println(heading.StyleID(), heading.Text(), err)
	_, err = body.AddStyledParagraph("Text", "Fancy")
	fmt.Println(errors.Is(err, diag.ErrInvalid), body.Text())
	// Output:
	// Heading1 Summary <nil>
	// true Summary
}

func TestAddStyledParagraph(t *testing.T) {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	_, err = body.AddStyledParagraph("x", "Headng 1")
	if !errors.Is(err, diag.ErrInvalid) || !strings.Contains(err.Error(), `no paragraph style "Headng 1"`) {
		t.Errorf("a missing style: %v", err)
	}
	if _, ok := body.Paragraph(0); ok {
		t.Error("a paragraph was appended with a missing style")
	}
	for _, style := range []string{"Heading1", "heading 9", "Title", ""} {
		if _, err := body.AddStyledParagraph(style, style); err != nil {
			t.Errorf("%q: %v", style, err)
		}
	}
	if p, _ := body.Paragraph(3); p.StyleID() != "" {
		t.Errorf("an empty style gave %q", p.StyleID())
	}
}

func TestNewHasNoParagraph(t *testing.T) {
	var file bytes.Buffer
	if _, err := document.New().WriteTo(&file); err != nil {
		t.Fatal(err)
	}
	d, err := document.OpenBytes(file.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	for b := range body.Blocks() {
		t.Errorf("a new document holds %T", b)
	}
	if _, err := body.AddParagraph("first line"); err != nil {
		t.Fatal(err)
	}
	if got := body.Text(); got != "first line" {
		t.Errorf("the text is %q", got)
	}
}
