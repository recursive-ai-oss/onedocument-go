package layout_test

import (
	"fmt"
	"os"
	"path/filepath"

	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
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
