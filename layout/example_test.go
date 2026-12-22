package layout_test

import (
	"fmt"
	"os"
	"path/filepath"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/mathbox"
)

func ExampleFonts_Shape() {
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Test")); err != nil {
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
	if err := fonts.Add(testfont.Build("Test")); err != nil {
		fmt.Println(err)
		return
	}
	shaped, _ := fonts.Shape(layout.Paragraph{Spans: []layout.Span{{Text: "one three", Style: &layout.Style{Font: "Test"}}}})
	narrowest, widest := shaped.Widths()
	fmt.Println(narrowest.Points(), widest.Points())
	// Output: 25 45
}

func ExampleFonts_AddDir() {
	dir, err := os.MkdirTemp("", "fonts")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "test.ttf"), testfont.Build("Test"), 0o600); err != nil {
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

func ExampleSetMath() {
	fonts := layout.NewFonts()
	// Any font with a MATH table will do; this one is made for tests.
	if err := fonts.Add(testfont.BuildMath("Cambria Math")); err != nil {
		fmt.Println(err)
		return
	}
	d := document.New()
	body, _ := d.Body()
	p, _ := body.Paragraph(0)
	eq, _ := p.AppendEquation("a/b")

	style := &layout.Style{Font: "Cambria Math", Size: 12 * layout.Point}
	math, err := layout.SetMath(equation.Found{Equation: eq, Display: true},
		mathbox.Options{Fonts: fonts.MathFonts(), Size: mathbox.Length(style.Size), Display: true}, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	// A display equation gets a line of its own.
	spans := layout.SplitDisplayMath([]layout.Span{{Text: "so", Style: style}, math.Span(style, 0)})
	shaped, _ := fonts.Shape(layout.Paragraph{Spans: spans})
	first := shaped.Line(0, 200*layout.Point)
	second := shaped.Line(first.Next, 200*layout.Point)
	fmt.Printf("%d spans, %q, %d equation\n", len(spans), first.Text, len(second.Equations))
	// Output: 3 spans, "so", 1 equation
}
