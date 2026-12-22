package pages_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/pages"
)

func ExamplePaint() {
	fonts := layout.NewFonts()
	if err := fonts.Add(testFont("Test")); err != nil {
		fmt.Println(err)
		return
	}
	d := document.New()
	body, _ := d.Body()
	body.AddParagraph("Hello, world")
	painted, err := pages.Paint(d, render.WithFonts(fonts))
	if err != nil {
		fmt.Println(err)
		return
	}
	// The page is Letter or A4 paper; at 72 pixels to the inch a pixel is a
	// point.
	img, err := painted.Image(0, 72)
	if err != nil {
		fmt.Println(err)
		return
	}
	w, h := painted.Size(0, 72)
	fmt.Println(len(painted.Pages), img.Bounds().Dx() == w && img.Bounds().Dy() == h)
	// Output: 1 true
}
