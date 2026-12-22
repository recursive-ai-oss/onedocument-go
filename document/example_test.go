package document_test

import (
	"bytes"
	"fmt"

	"recursiveai.org/go/onedocument/document"
)

func Example() {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		panic(err)
	}
	if _, err := d.Styles().AddBuiltIn("Heading 1"); err != nil {
		panic(err)
	}
	title, _ := body.Paragraph(0)
	title.SetText("Report")
	title.SetStyle("Heading 1")

	id, _ := d.Numbering().AddList(document.NumberedList())
	for _, s := range []string{"Plan", "Build"} {
		p, _ := body.AddParagraph(s)
		p.SetList(id, 0)
	}

	var file bytes.Buffer
	if _, err := d.WriteTo(&file); err != nil {
		panic(err)
	}
	again, err := document.OpenBytes(file.Bytes())
	if err != nil {
		panic(err)
	}
	body, _ = again.Body()
	for p := range body.Paragraphs() {
		label, _ := p.ListLabel()
		f := p.Format()
		fmt.Printf("%s|%s|%s\n", f.StyleID, label.Text, p.Text())
	}
	// Output:
	// Heading1||Report
	// Normal|1.|Plan
	// Normal|2.|Build
}

func ExampleRun_Format() {
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("")
	r, _ := p.AddRun("big")
	r.SetFormat(document.RunProperties{Bold: document.Set(true), Size: document.Set(document.HalfPointsFromPoints(18))})

	f := r.Format()
	fmt.Println(f.ASCII, f.Size.Points(), f.Bold)
	_, stated := r.Direct().Italic.Get()
	fmt.Println(stated)
	// Output:
	// Calibri 18 true
	// false
}

func ExampleStory_AddTable() {
	d := document.New()
	body, _ := d.Body()
	t, err := body.AddTable([][]string{{"Item", "Price"}, {"Tea", "3"}})
	if err != nil {
		panic(err)
	}
	t.InsertRow(2)
	cell, _ := t.Cell(2, 0)
	cell.SetText("Coffee")
	for c := range t.Logical().Cells() {
		fmt.Printf("%d,%d %q\n", c.Row, c.Column, c.Text())
	}
	// Output:
	// 0,0 "Item"
	// 0,1 "Price"
	// 1,0 "Tea"
	// 1,1 "3"
	// 2,0 "Coffee"
	// 2,1 ""
}

func ExampleDocument_Sections() {
	d := document.New()
	sections, err := d.Sections()
	if err != nil {
		panic(err)
	}
	header, _ := sections[0].AddHeader(document.DefaultHeader)
	p, _ := header.Paragraph(0)
	p.SetText("Confidential")

	s := sections[0].Setup()
	fmt.Println(s.Width.Points(), s.Height.Points())
	h, _ := sections[0].Header(document.DefaultHeader)
	fmt.Println(h.Text())
	// Output:
	// 612 792
	// Confidential
}

func ExampleDocument_ExtractText() {
	d := document.New()
	body, _ := d.Body()
	body.AddParagraph("Hello, world")
	text, err := d.ExtractText()
	if err != nil {
		panic(err)
	}
	fmt.Printf("%q\n", text)
	// Output:
	// "\nHello, world\n"
}
