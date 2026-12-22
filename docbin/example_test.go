package docbin_test

import (
	"fmt"
	"log"
	"strings"

	"recursiveai.org/go/onedocument/docbin"
)

func ExampleReadFile() {
	doc, loss, err := docbin.ReadFile("../officecrypt/testdata/plain.doc")
	if err != nil {
		log.Fatal(err)
	}
	text, err := doc.ExtractText()
	if err != nil {
		log.Fatal(err)
	}
	first, _, _ := strings.Cut(text, "\n")
	fmt.Println(first)
	fmt.Println("nothing lost:", loss.Lossless())
	// Output:
	// Hello from an encrypted document.
	// nothing lost: true
}

func ExampleOpenFile() {
	f, err := docbin.OpenFile("../officecrypt/testdata/rc4.doc", docbin.WithPassword("test-password"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(f.Info().Version, f.Encrypted())
	for p := range f.Paragraphs() {
		fmt.Printf("%q\n", f.Text(p.Start, p.Start+5))
		break
	}
	// Output:
	// 257 true
	// "Hello"
}
