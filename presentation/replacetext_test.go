package presentation_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/presentation"
)

func ExamplePresentation_ReplaceText() {
	deck := presentation.New()
	slide, _ := deck.AddSlide(deck.Layout("Title Only"))
	slide.SetTitle("Results 2025")
	report, err := deck.ReplaceText("2025", "2026")
	fmt.Println(len(report.Items), err)
	fmt.Println(slide.Title())
	// Output:
	// 1 <nil>
	// Results 2026
}
