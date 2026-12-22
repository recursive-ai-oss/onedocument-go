package slides_test

import (
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/render/slides"
)

func deck() (*presentation.Presentation, error) {
	p, err := presentation.New()
	if err != nil {
		return nil, err
	}
	s, err := p.AddSlide(p.Layout("Blank"))
	if err != nil {
		return nil, err
	}
	shape, err := s.AddShape("ellipse", presentation.Rect{Width: 914400, Height: 914400})
	if err != nil {
		return nil, err
	}
	return p, shape.Properties().SetFill(drawing.Solid(drawing.SRGB(drawing.RGB{R: 255})))
}

func ExamplePaint() {
	p, err := deck()
	if err != nil {
		fmt.Println(err)
		return
	}
	painted, err := slides.Paint(p)
	if err != nil {
		fmt.Println(err)
		return
	}
	// At 72 pixels to the inch a pixel is a point.
	img, err := painted.Image(0, 72)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(img.NRGBAAt(36, 36))
	fmt.Println(img.NRGBAAt(2, 2))
	// Output:
	// {255 0 0 255}
	// {255 255 255 255}
}

func TestImageLimits(t *testing.T) {
	p, err := deck()
	if err != nil {
		t.Fatal(err)
	}
	painted, err := slides.Paint(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := painted.Image(0, 1e9); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("a huge image: %v", err)
	}
	if _, err := painted.Image(1, 72); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("a page that is not there: %v", err)
	}
}
