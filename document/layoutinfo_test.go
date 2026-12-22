package document_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/document"
)

func ExampleDocument_LayoutSettings() {
	s := document.New().LayoutSettings()
	fmt.Println(s.CompatibilityMode >= 12, s.MirrorMargins)
	// Output: true false
}

func ExampleDocument_EmbeddedFonts() {
	for _, f := range document.New().EmbeddedFonts() {
		fmt.Println(f.Family)
	}
	fmt.Println("done")
	// Output: done
}

func ExampleCell_StatedMargins() {
	d := document.New()
	body, _ := d.Body()
	table, _ := body.AddTable([][]string{{"a"}})
	cell, _ := table.Cell(0, 0)
	// The Table Grid style states them.
	left, stated := cell.StatedMargins().Left.Get()
	fmt.Println(left.Points(), stated)
	// Output: 5.4 true
}
