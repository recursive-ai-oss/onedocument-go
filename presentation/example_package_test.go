package presentation_test

import (
	"fmt"
	"log"

	"recursiveai.org/go/onedocument/presentation"
)

func ExamplePresentation_InsertSlides() {
	from, _ := presentation.New()
	s, _ := from.AddSlide(from.Layout("Title Slide"))
	to, _ := presentation.New()
	added, err := to.InsertSlides([]*presentation.Slide{s}, -1, presentation.UseDestinationFormatting)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(added.Slides), added.Masters, added.Images)
	// Output: 1 0 0
}

func ExampleShape_References() {
	p, _ := presentation.New()
	s, _ := p.AddSlide(p.Layout("Title Slide"))
	box, _ := s.AddTextBox(presentation.Rect{Width: 100, Height: 100}, "no links here")
	refs, err := box.References()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(refs))
	// Output: 0
}

func ExamplePresentation_Commit() {
	p, _ := presentation.New()
	p.AddSlide(p.Layout("Title Slide"))
	if err := p.Commit(); err != nil {
		log.Fatal(err)
	}
	// The parts of p.Package now show the new slide.
	fmt.Println(p.SlideCount())
	// Output: 1
}
