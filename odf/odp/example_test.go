package odp_test

import (
	"bytes"
	"fmt"

	"recursiveai.org/go/onedocument/odf/odp"
	"recursiveai.org/go/onedocument/presentation"
)

func ExampleWrite() {
	p, err := presentation.New()
	if err != nil {
		fmt.Println(err)
		return
	}
	if _, err := p.AddSlide(p.Layout("Title Slide")); err != nil {
		fmt.Println(err)
		return
	}
	var file bytes.Buffer
	if _, err := odp.Write(&file, p); err != nil {
		fmt.Println(err)
		return
	}
	back, _, err := odp.ReadBytes(file.Bytes())
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(back.SlideCount())
	// Output: 1
}
