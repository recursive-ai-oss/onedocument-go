package smlext_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema/smlext"
)

func ExampleSleSlicer() {
	d, err := markup.Parse([]byte(`<e name="Summary"/>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	// A view is a typed window on a node: reading and writing go to the tree.
	v := smlext.SleSlicer{Node: d.Root()}
	fmt.Println(v.Name())
	// Output: Summary true
}
