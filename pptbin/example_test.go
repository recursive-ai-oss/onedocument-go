package pptbin_test

import (
	"fmt"
	"log"

	"recursiveai.org/go/onedocument/pptbin"
)

func ExampleReadFile() {
	p, _, err := pptbin.ReadFile("../officecrypt/testdata/plain.ppt")
	if err != nil {
		log.Fatal(err)
	}
	slides := 0
	for range p.Slides() {
		slides++
	}
	fmt.Println("slides:", slides)
	// Output:
	// slides: 1
}

func ExampleOpenFile() {
	f, err := pptbin.OpenFile("../officecrypt/testdata/plain.ppt")
	if err != nil {
		log.Fatal(err)
	}
	size := f.SlideSize()
	fmt.Println(len(f.Slides()), size.CX > 0, f.Encrypted(), f.HasVBA())
	// Output:
	// 1 true false false
}
