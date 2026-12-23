// Package presentation reads, edits, creates and writes PowerPoint
// presentations in the Office Open XML formats (PPTX, PPTM, POTX, POTM, PPSX,
// PPSM and PPAM; ECMA-376 Part 1, clause 19), Transitional and Strict, as zip
// files or as Flat OPC.
//
// Close a Presentation that OpenFile opened.
//
//	deck, err := presentation.OpenFile("deck.pptx")
//	if err != nil {
//		return err
//	}
//	defer deck.Close()
//	for slide := range deck.Slides() {
//		fmt.Println(slide.Title())
//	}
//
// The model is a set of views over the XML of the package. Nothing is copied
// out of it: a slide, layout or master is parsed when it is first used, an edit
// changes only what it has to, and markup the package does not know about stays
// where it was. Parts that were not edited are written back byte for byte.
//
// A slide inherits from its layout, the layout from its master, and the master
// from the presentation. [Shape.Chain] and
// [Shape.Transform] follow that inheritance, and [Slide.Resolve] answers what
// shapes, text and backgrounds look like with all of it applied, against the
// theme and colour map.
//
// A [Presentation] may be read by several goroutines at once, but not while one
// of them changes it.
package presentation
