// Package smartart reads, edits and lays out SmartArt diagrams (ECMA-376 Part
// 1, 21.4) in documents, workbooks and presentations.
//
// Listing the diagrams of a file:
//
//	pkg, err := opc.OpenFile("deck.pptx")
//	if err != nil {
//		return err
//	}
//	defer pkg.Close()
//	frames, err := smartart.Find(pkg)
//	if err != nil {
//		return err
//	}
//	for _, f := range frames {
//		fmt.Println(f.Host, f.DataPart)
//	}
//
// A diagram is a frame that points at four parts: the data model (the tree of
// texts), the layout definition (how to arrange it), the quick style and the
// colour transform. Office adds a fifth, the drawing: the shapes it laid out,
// kept as a cache ([MS-ODRAWXML] 2.3).
//
// # Stored or laid out
//
// [Diagram.Shapes] paints the stored drawing when it still shows the data, and
// runs the layout definition when there is none or it is out of date.
//
// # Editing
//
// Edits through [Node] change the data model. The stored drawing and the data
// model's pointer to it are then removed, so that nothing shows the old
// diagram: Office lays it out again from the definition when it opens the file.
// [Diagram.StoreDrawing] writes a drawing laid out by this package, for
// readers that cannot lay out.
//
// # What the layout does not do
//
// The standard describes the algorithms in outline only. This package runs the
// composite, linear, snake, cycle, hierarchy, connector, pyramid, space and
// text algorithms with their constraints and the font size rules. Positions
// are close to Office's for simple layouts and differ for elaborate ones. The
// rules that grow boxes and the user's manual moves and resizes are not
// applied.
package smartart
