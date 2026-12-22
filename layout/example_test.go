package layout_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/layout"
)

func ExampleLayout() {
	fonts := layout.NewFonts()
	// The font of a new document is not in the set: another one stands in.
	if err := fonts.Add(testFont("Test")); err != nil {
		fmt.Println(err)
		return
	}
	d := document.New()
	body, _ := d.Body()
	first, _ := body.Paragraph(0)
	first.SetText("Hello, world")

	result, err := layout.Layout(d, layout.WithFonts(fonts))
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

func ExampleFonts_Shape() {
	fonts := layout.NewFonts()
	if err := fonts.Add(testFont("Test")); err != nil {
		fmt.Println(err)
		return
	}
	shaped, err := fonts.Shape(layout.Paragraph{
		Spans: []layout.Span{{Text: "the quick brown fox jumps", Style: &layout.Style{Font: "Test"}}},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	// Each line may have a width of its own.
	width := 50 * layout.Point
	for at := 0; ; {
		line := shaped.Line(at, width)
		fmt.Printf("%q\n", line.Text)
		if line.Last {
			break
		}
		at, width = line.Next, 100*layout.Point
	}
	// Output:
	// "the quick"
	// "brown fox jumps"
}

func ExampleShaped_Widths() {
	fonts := layout.NewFonts()
	if err := fonts.Add(testFont("Test")); err != nil {
		fmt.Println(err)
		return
	}
	shaped, _ := fonts.Shape(layout.Paragraph{Spans: []layout.Span{{Text: "one three", Style: &layout.Style{Font: "Test"}}}})
	narrowest, widest := shaped.Widths()
	fmt.Println(narrowest.Points(), widest.Points())
	// Output: 25 45
}

func ExampleWithMaxPages() {
	fonts := layout.NewFonts()
	if err := fonts.Add(testFont("Test")); err != nil {
		fmt.Println(err)
		return
	}
	d := document.New()
	body, _ := d.Body()
	body.AddParagraph("first\fsecond")

	result, err := layout.LayoutContext(context.Background(), d, layout.WithFonts(fonts), layout.WithMaxPages(1))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(len(result.Pages), result.Notes)
	// Output: 1 [layout.page-limit]
}

func ExampleFonts_AddDir() {
	dir, err := os.MkdirTemp("", "fonts")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "test.ttf"), testFont("Test"), 0o600); err != nil {
		fmt.Println(err)
		return
	}

	fonts := layout.NewFonts()
	if err := fonts.AddDir(dir); err != nil {
		fmt.Println(err)
		return
	}
	// Characters a font lacks are looked for in this family first.
	fmt.Println(fonts.Fallback("Test"))
	// Output: true
}

func ExampleResult_Pieces() {
	fonts := layout.NewFonts()
	if err := fonts.Add(testFont("Test")); err != nil {
		fmt.Println(err)
		return
	}
	d := document.New()
	body, _ := d.Body()
	body.AddParagraph("one\ftwo")
	body.AddParagraph("three")

	result, err := layout.Layout(d, layout.WithFonts(fonts))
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
	if err := fonts.Add(testFont("Test")); err != nil {
		fmt.Println(err)
		return
	}
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("Figure ")
	p.AddField("SEQ figure", "9")

	for _, options := range [][]layout.Option{{layout.WithFonts(fonts)}, {layout.WithFonts(fonts), layout.WithUpdatedFields()}} {
		result, err := layout.Layout(d, options...)
		if err != nil {
			fmt.Println(err)
			return
		}
		lines := result.Pages[0].Body
		fmt.Println(lines[len(lines)-1].Text)
	}
	// Output:
	// Figure 9
	// Figure 1
}
