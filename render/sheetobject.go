package render

import (
	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
)

// SheetObject is a drawing object on a painted page of a workbook, as
// [WithObjectPainter] gets it. List and NewID are for use during that call: the
// list of a page already written to a file serves the next one.
type SheetObject struct {
	// Sheet is the name of the sheet.
	Sheet string
	// Page is the page, counted from 0.
	Page int
	// Anchor is the anchor element of the drawing part, which holds the object.
	Anchor markup.Node
	// Box is where the whole object is on the page.
	Box layout.Rect
	// List is that of the page, to add to in CSS pixels (96 to the inch) from
	// its top left corner. What is added shows where the object may: it is cut
	// at the edge of the printed cells. Every push must be popped.
	List *onerender.DisplayList
	// NewID gives an id for an item added to List: the list takes each only
	// once, and not zero.
	NewID func() onerender.ItemID
}
