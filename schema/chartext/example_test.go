package chartext_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema/chartext"
)

func ExampleCxExtension() {
	d, err := markup.Parse([]byte(`<e uri="{demo}"/>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	// A view is a typed window on a node: reading and writing go to the tree.
	v := chartext.CxExtension{Node: d.Root()}
	fmt.Println(v.URI())
	// Output: {demo} true
}
