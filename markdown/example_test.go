package markdown_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/markdown"
)

func ExampleParse() {
	file, err := markdown.Parse([]byte("---\ntitle: Notes\n---\n# One\n\nSome *text*.\n"))
	if err != nil {
		panic(err)
	}
	fmt.Println(file.FrontMatter)
	for block := range file.Root.Children() {
		fmt.Println(block.Kind == markdown.Heading, block.Kind == markdown.Paragraph)
	}
	// Output:
	// [{title Notes}]
	// true false
	// false true
}
