package pml_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema/pml"
)

func ExampleExtension() {
	d, err := markup.Parse([]byte(`<e uri="{demo}"/>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	// A view is a typed window on a node: reading and writing go to the tree.
	v := pml.Extension{Node: d.Root()}
	fmt.Println(v.URI())
	// Output: {demo} true
}
