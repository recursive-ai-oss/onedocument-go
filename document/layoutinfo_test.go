package document_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/document"
)

func ExampleDocument_LayoutSettings() {
	s := document.New().LayoutSettings()
	fmt.Println(s.CompatibilityMode >= 12, s.MirrorMargins)
	// Output: true false
}

func ExampleDocument_EmbeddedFonts() {
	for _, f := range document.New().EmbeddedFonts() {
		fmt.Println(f.Family)
	}
	fmt.Println("done")
	// Output: done
}
