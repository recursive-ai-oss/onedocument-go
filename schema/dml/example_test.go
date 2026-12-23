package dml_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema/dml"
)

func ExampleGeomGuide() {
	d, err := markup.Parse([]byte(`<e name="Summary"/>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	// A view is a typed window on a node: reading and writing go to the tree.
	v := dml.GeomGuide{Node: d.Root()}
	fmt.Println(v.Name())
	// Output: Summary true
}
