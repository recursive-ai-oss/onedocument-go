package omath_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema/omath"
)

func ExampleString() {
	d, err := markup.Parse([]byte(`<e xmlns:n="http://schemas.openxmlformats.org/officeDocument/2006/math" n:val="4472C4"/>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	// A view is a typed window on a node: reading and writing go to the tree.
	v := omath.String{Node: d.Root()}
	fmt.Println(v.Val())
	// Output: 4472C4 true
}
