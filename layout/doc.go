// Package layout is the text and drawing core that the layout of every kind of
// document is built on. It knows nothing of documents: package flow lays out
// word-processing documents, package slides presentations and package sheets
// workbooks, each in a directory below this one, so that a program links only
// the format it lays out.
//
// # Text core
//
// The core breaks one paragraph of styled text into lines: shaping, the
// bidirectional algorithm, break opportunities, tab stops, justification,
// indents, line spacing and font fallback. It knows nothing of pages: a
// [Paragraph] is shaped once with [Fonts.Shape] and then broken one line at a
// time, each at whatever width the caller has there.
// An equation set with [SetMath] is a span of the paragraph like any other: its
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
// Layout uses only the fonts it is given: those added to a [Fonts] set, those a
// document embeds when its layout is asked to use them, and those installed on
// the system when [Fonts.AddSystem] is called.
//
// # Concurrency
//
// A Fonts set that is no longer being added to may be used by several layouts
// at once.
package layout
