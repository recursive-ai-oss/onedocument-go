package shared_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema/shared"
)

func ExampleSources() {
	d, err := markup.Parse([]byte(`<e URI="{demo}"/>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	// A view is a typed window on a node: reading and writing go to the tree.
	v := shared.Sources{Node: d.Root()}
	fmt.Println(v.URI())
	// Output: {demo} true
}
