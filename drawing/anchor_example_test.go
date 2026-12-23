package drawing_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

func ExampleSheetAnchors() {
	doc, err := markup.Parse([]byte(`<wsDr xmlns="` + drawing.SheetDrawingNamespace + `"
  xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006">
 <mc:AlternateContent>
  <mc:Choice xmlns:a14="http://schemas.microsoft.com/office/drawing/2010/main" Requires="a14">
   <twoCellAnchor editAs="oneCell"><from><col>1</col><row>2</row></from><to><col>3</col><row>4</row></to></twoCellAnchor>
  </mc:Choice>
  <mc:Fallback/>
 </mc:AlternateContent>
</wsDr>`))
	if err != nil {
		return
	}
	for n := range drawing.SheetAnchors(doc.Root()) {
		if a, ok := drawing.ParseSheetAnchor(n); ok {
			fmt.Println(a.EditAs, a.From.Column, a.From.Row, a.To.Column, a.To.Row)
		}
	}
	// Output: oneCell 1 2 3 4
}
