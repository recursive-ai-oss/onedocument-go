package slides_test

import (
	"fmt"
	"strings"

	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/slides"
	"recursiveai.org/go/onedocument/presentation"
)

func ExampleWithAutofit() {
	p, _ := presentation.New()
	slide, _ := p.AddSlide(p.Layout("Blank"))
	// A new text box grows with its text; this one holds more than it can.
	slide.AddTextBox(presentation.Rect{Width: 2540000, Height: 508000}, strings.Repeat("more words ", 20))

	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Test")); err != nil {
		fmt.Println(err)
		return
	}
	for _, mode := range []layout.Autofit{layout.AutofitStored, layout.AutofitStoredFirst} {
		result, err := slides.Layout(p, slides.WithFonts(fonts), slides.WithAutofit(mode))
		if err != nil {
			fmt.Println(err)
			return
		}
		for _, block := range result.Pages[0].Blocks {
			if shape, ok := block.Source.(*slides.Object); ok && len(block.Lines) == 0 {
				fmt.Println(shape.Box.Height > layout.Pt(40))
			}
		}
	}
	// Output:
	// false
	// true
}
