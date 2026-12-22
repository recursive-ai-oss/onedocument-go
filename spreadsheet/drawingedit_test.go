package spreadsheet_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func ExampleSheet_EditDrawings() {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	s.AddPicture(spreadsheet.Ref{Row: 1, Col: 1}, spreadsheet.Picture{
		Data: []byte("\x89PNG\r\n\x1a\n"), ContentType: "image/png", Extension: "png", Width: 9525, Height: 9525,
	})
	// The change is kept because the function reports it.
	s.EditDrawings(func(root markup.Node) bool {
		for n := range root.Descendants() {
			if n.LocalName() == "cNvPr" {
				n.SetAttr("", "descr", "A logo")
			}
		}
		return true
	})
	s.EditDrawings(func(root markup.Node) bool {
		for n := range root.Descendants() {
			if n.LocalName() == "cNvPr" {
				descr, _ := n.Attr("", "descr")
				fmt.Println(descr)
			}
		}
		return false
	})
	// Output:
	// A logo
}
