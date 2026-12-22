package dmlext_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema/dmlext"
)

func ExampleInkBrushProperty() {
	d, err := markup.Parse([]byte(`<brushProperty name="inkEffects" value="pencil"/>`))
	if err != nil {
		panic(err)
	}
	v, _ := dmlext.InkBrushProperty{Node: d.Root()}.Value()
	fmt.Println(v)
	// Output: pencil
}
