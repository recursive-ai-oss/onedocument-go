package wml_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema/wml"
)

func ExampleTc() {
	d, err := markup.Parse([]byte(`<e xmlns:n="http://schemas.openxmlformats.org/wordprocessingml/2006/main" n:id="42"/>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	// A view is a typed window on a node: reading and writing go to the tree.
	v := wml.Tc{Node: d.Root()}
	fmt.Println(v.ID())
	// Output: 42 true
}
