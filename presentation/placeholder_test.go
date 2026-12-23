package presentation_test

import (
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/textops"
)

func ExampleSlide_SetTitle() {
	p := presentation.New()
	s, err := p.AddSlide(p.Layout("Title and Content"))
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := s.SetTitle("Plan"); err != nil {
		fmt.Println(err)
	}
	if body, ok := s.Placeholder(presentation.PlaceholderBody); ok {
		if err := body.SetText("First\nSecond"); err != nil {
			fmt.Println(err)
		}
	}
	hits, _ := p.Find(textops.Query{Find: "Second"}, presentation.SearchParts(presentation.SlidePart))
	fmt.Println(s.Title(), len(hits))
	// Output:
	// Plan 1
}

func TestPlaceholders(t *testing.T) {
	p := presentation.New()
	title, err := p.AddSlide(p.Layout("Title Slide"))
	if err != nil {
		t.Fatal(err)
	}
	// A title slide has a centred title.
	if err := title.SetTitle("Centred"); err != nil || title.Title() != "Centred" {
		t.Error(title.Title(), err)
	}
	if _, ok := title.Placeholder(presentation.PlaceholderBody); ok {
		t.Error("a title slide has no body")
	}
	blank, err := p.AddSlide(p.Layout("Blank"))
	if err != nil {
		t.Fatal(err)
	}
	if err := blank.SetTitle("x"); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
}
