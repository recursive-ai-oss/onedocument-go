package document_test

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"log"

	"recursiveai.org/go/onedocument/document"
)

func ExampleDrawing_Pictures() {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, 4, 2))); err != nil {
		log.Fatal(err)
	}
	d := document.New()
	body, err := d.Body()
	if err != nil {
		log.Fatal(err)
	}
	p, err := body.AddParagraph("")
	if err != nil {
		log.Fatal(err)
	}
	if _, err := p.AddPicture(document.Picture{Data: data.Bytes(), Description: "a logo"}); err != nil {
		log.Fatal(err)
	}
	for _, item := range p.Items() {
		if drawing, ok := item.Drawing(); ok {
			for picture := range drawing.Pictures() {
				fmt.Println(picture.Description, picture.Width, picture.Height, picture.Image().ContentType())
			}
		}
	}
	// Output: a logo 38100 19050 image/png
}
