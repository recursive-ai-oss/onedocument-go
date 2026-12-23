package diagramml_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema/diagramml"
)

func ExampleName() {
	d, err := markup.Parse([]byte(`<e val="4472C4"/>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	// A view is a typed window on a node: reading and writing go to the tree.
	v := diagramml.Name{Node: d.Root()}
	fmt.Println(v.Val())
	// Output: 4472C4 true
}
