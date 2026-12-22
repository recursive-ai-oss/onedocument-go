package presentation_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/presentation"
)

func ExampleSlide_SetShapeTree() {
	p := newDeck()
	s := p.Slide(0)
	tree := s.Node().FirstElement().FirstElement()
	// The same shapes under the same markup; a real caller changes it first.
	err := s.SetShapeTree(string(tree.XML()))
	n := 0
	for range s.Shapes() {
		n++
	}
	fmt.Println(n, err)
	// Output: 2 <nil>
}

func ExampleSlide_EmbedPicture() {
	p, _ := presentation.New()
	s, _ := p.AddSlide(p.Layout("Blank"))
	id, err := s.EmbedPicture([]byte("\x89PNG\r\n\x1a\n"))
	fmt.Println(id != "", err)
	// Output: true <nil>
}
