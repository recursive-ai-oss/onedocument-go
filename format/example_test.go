package format_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/format"
)

func ExampleDetectBytes() {
	info, err := format.DetectBytes([]byte(`{\rtf1 Hello}`))
	if err != nil {
		panic(err)
	}
	fmt.Println(info.Format, info.Format.Kind(), info.Format.MediaType())
	// Output: rtf word application/rtf
}

func ExampleByExtension() {
	f := format.ByExtension("report.DOCX")
	fmt.Println(f, f.Kind(), f.MediaType() != "")
	// Output: docx word true
}
