package htmlslides_test

import (
	"os"

	"recursiveai.org/go/onedocument/html"
	"recursiveai.org/go/onedocument/html/htmlslides"
	"recursiveai.org/go/onedocument/presentation"
)

func ExampleWrite() {
	p, err := presentation.New()
	if err != nil {
		panic(err)
	}
	s, err := p.AddSlide(p.Layout("Title Only"))
	if err != nil {
		panic(err)
	}
	if err := s.SetNotesText("Say hello"); err != nil {
		panic(err)
	}
	if _, err := htmlslides.Write(os.Stdout, p, html.Fragment()); err != nil {
		panic(err)
	}
	// Output:
	// <section>
	// <aside>
	// <h3>Notes</h3>
	// <p>Say hello</p>
	// </aside>
	// </section>
}
