package vml_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema/vml"
)

func ExampleArc() {
	d, err := markup.Parse([]byte(`<e id="42"/>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	// A view is a typed window on a node: reading and writing go to the tree.
	v := vml.Arc{Node: d.Root()}
	fmt.Println(v.ID())
	// Output: 42 true
}
