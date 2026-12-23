package presentation_test

import (
	"fmt"
	"testing"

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

func TestReplaceTextMatchesCase(t *testing.T) {
	deck := presentation.New()
	slide, err := deck.AddSlide(deck.Layout("Title Only"))
	if err != nil {
		t.Fatal(err)
	}
	if err := slide.SetTitle("Acme ACME acme"); err != nil {
		t.Fatal(err)
	}
	if _, err := deck.ReplaceText("Acme", "X"); err != nil {
		t.Fatal(err)
	}
	if got := slide.Title(); got != "X ACME acme" {
		t.Errorf("got %q", got)
	}
}
