package xdr_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema/xdr"
)

func ExampleRel() {
	d, err := markup.Parse([]byte(`<e xmlns:n="http://schemas.openxmlformats.org/officeDocument/2006/relationships" n:id="demo"/>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	// A view is a typed window on a node: reading and writing go to the tree.
	v := xdr.Rel{Node: d.Root()}
	fmt.Println(v.RID())
	// Output: demo true
}
