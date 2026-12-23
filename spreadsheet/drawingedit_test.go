package spreadsheet_test

import (
	"testing"

	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func TestEditDrawings(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	s.AddPicture(spreadsheet.Ref{Row: 1, Column: 1}, spreadsheet.Picture{
		Data: []byte("\x89PNG\r\n\x1a\n"), ContentType: "image/png", Extension: "png", Width: 9525, Height: 9525,
	})
	// The change is kept because the function reports it.
	bridge.EditDrawings(s, func(root markup.Node) bool {
		for n := range root.Descendants() {
			if n.LocalName() == "cNvPr" {
				n.SetAttr("", "descr", "A logo")
			}
		}
		return true
	})
	bridge.EditDrawings(s, func(root markup.Node) bool {
		for n := range root.Descendants() {
			if n.LocalName() == "cNvPr" {
				if descr, _ := n.Attr("", "descr"); descr != "A logo" {
					t.Error("description", descr)
				}
			}
		}
		return false
	})

}
