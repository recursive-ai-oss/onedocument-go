package dmlext_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema/dmlext"
)

func ExampleMsinkCtxNode() {
	d, err := markup.Parse([]byte(`<e id="42"/>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	// A view is a typed window on a node: reading and writing go to the tree.
	v := dmlext.MsinkCtxNode{Node: d.Root()}
	fmt.Println(v.ID())
	// Output: 42 true
}
