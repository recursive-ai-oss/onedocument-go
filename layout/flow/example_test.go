package flow_test

import (
	"context"
	"fmt"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/flow"
)

func ExampleLayout() {
	fonts := layout.NewFonts()
	// The font of a new document is not in the set: another one stands in.
	if err := fonts.Add(testfont.Build("Test")); err != nil {
		fmt.Println(err)
		return
	}
	d := document.New()
	body, _ := d.Body()
	first, _ := body.Paragraph(0)
	first.SetText("Hello, world")

	result, err := flow.Layout(d, flow.WithFonts(fonts))
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, page := range result.Pages {
		for _, line := range page.Body {
			fmt.Printf("page %d, %.0f pt down: %s\n", page.Number, line.Top.Points(), line.Text)
		}
	}
	for _, s := range result.Substitutions {
		fmt.Println(s.Requested, "->", s.Actual, s.Kind)
	}
	// Output:
	// page 1, 72 pt down: Hello, world
	// Calibri -> Test generic
}

func ExampleWithMaxPages() {
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Test")); err != nil {
		fmt.Println(err)
		return
	}
	d := document.New()
	body, _ := d.Body()
	body.AddParagraph("first\fsecond")

	result, err := flow.LayoutContext(context.Background(), d, flow.WithFonts(fonts), flow.WithMaxPages(1))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(len(result.Pages), result.Notes)
	// Output: 1 [layout.page-limit]
}

func ExampleResult_Pieces() {
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Test")); err != nil {
		fmt.Println(err)
		return
	}
	d := document.New()
	body, _ := d.Body()
	body.AddParagraph("one\ftwo")
	body.AddParagraph("three")

	result, err := flow.Layout(d, flow.WithFonts(fonts))
	if err != nil {
		fmt.Println(err)
		return
	}
	// The paragraph that runs onto the second page starts on the first.
	for _, piece := range result.Pieces(1) {
		fmt.Println("page", piece.Page, len(piece.Blocks), "blocks")
	}
	// Output:
	// page 1 2 blocks
	// page 2 1 blocks
}

func ExampleWithUpdatedFields() {
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Test")); err != nil {
		fmt.Println(err)
		return
	}
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("Status: ")
	p.AddField(`QUOTE "final"`, "draft")

	for _, options := range [][]flow.Option{{flow.WithFonts(fonts)}, {flow.WithFonts(fonts), flow.WithUpdatedFields()}} {
		result, err := flow.Layout(d, options...)
		if err != nil {
			fmt.Println(err)
			return
		}
		lines := result.Pages[0].Body
		fmt.Println(lines[len(lines)-1].Text)
	}
	// Output:
	// Status: draft
	// Status: final
}
