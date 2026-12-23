package document_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/document"
)

func ExampleDocument_DetachedParagraphs() {
	d := document.New()
	style, _ := d.Styles().AddBuiltIn("heading 1")

	paragraphs, err := d.DetachedParagraphs(`<w:p><w:pPr><w:pStyle w:val="` + style.ID + `"/></w:pPr><w:r><w:t>Contents</w:t></w:r></w:p>`)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(paragraphs[0].Text(), paragraphs[0].Format().OutlineLevel)
	// Output: Contents 0
}

func ExampleDocument_NoteSeparator() {
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("text")
	if _, err := d.AddFootnote(document.Position{Paragraph: p}, "a note"); err != nil {
		fmt.Println(err)
		return
	}
	_, separator := d.NoteSeparator(document.FootnoteStory, false)
	_, endnotes := d.NoteSeparator(document.EndnoteStory, false)
	fmt.Println(separator, endnotes)
	// Output: true false
}
