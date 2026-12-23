// Package layout is the text and drawing core that the layout of every kind of
// document is built on. It knows nothing of documents: package pages lays out
// word-processing documents, package slides presentations and package sheets
// workbooks, each in a directory below this one, so that a program links only
// the format it lays out.
//
// Breaking a paragraph into lines starts from the fonts:
//
//	fonts := layout.NewFonts()
//	if err := fonts.AddDir("fonts"); err != nil {
//		return err
//	}
//	shaped, err := fonts.Shape(layout.Paragraph{Spans: []layout.Span{{Text: "Hello"}}})
//	if err != nil {
//		return err
//	}
//	fmt.Println(shaped.Widths())
//
// # Text core
//
// The core breaks one paragraph of styled text into lines: shaping, the
// bidirectional algorithm, break opportunities, tab stops, justification,
// indents, line spacing and font fallback. It knows nothing of pages: a
// [Paragraph] is shaped once with [Fonts.Shape] and then broken one line at a
// time, each at whatever width the caller has there.
// An equation of a document is a span of its paragraph like any other: its
// glyphs become runs of its line.
//
// # Canvas
//
// A [Canvas] is a page of things at fixed places: blocks of lines, filled
// rectangles and strokes, each leading back to what it draws.
//
// # Geometry
//
// All positions are [Length] values, whole numbers of a fixed unit, measured
// from the top left corner with y growing downwards. Text is set with integer
// arithmetic only, so it lies the same on every platform.
//
// # Fonts
//
// The text core uses only the fonts of its [Fonts] set: those added to it, and
// those installed on the system when [Fonts.AddSystem] is called. The layout of
// a document, without fonts given to it, uses those of the system; it also uses
// the fonts a document embeds.
//
// # Concurrency
//
// A Fonts set that is no longer being added to may be used by several layouts
// at once.
package layout
