package pmlext_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema/pmlext"
)

func ExampleP173Track() {
	d, err := markup.Parse([]byte(`<e id="42"/>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	// A view is a typed window on a node: reading and writing go to the tree.
	v := pmlext.P173Track{Node: d.Root()}
	fmt.Println(v.ID())
	// Output: 42 true
}
