// Package layout turns documents into pages: where every line, table, rule and
// filled rectangle goes.
//
// # Text core
//
// The core breaks one paragraph of styled text into lines: shaping, the
// bidirectional algorithm, break opportunities, tab stops, justification,
// indents, line spacing and font fallback. It knows nothing of pages: a
// [Paragraph] is shaped once with [Fonts.Shape] and then broken one line at a
// time, each at whatever width the caller has there.
//
// # Pages
//
// [Layout] lays out a word-processing document: sections, columns, headers and
// footers, lists, tables, footnotes and endnotes, floating objects with the
// text that goes around them, text boxes, frames and watermarks, and the rules
// that decide where pages break. The result is a tree of [Page], [Line],
// [Table] and [Float] values that leads back to the document it came from.
// Equations are set by package mathbox: their glyphs are runs of their line and
// their rules fills of the page. What was left out or approximated is listed in
// [Result.Notes].
//
// # Fields
//
// PAGE, NUMPAGES, SECTION and SECTIONPAGES show the values of the layout. Other
// fields show the result the document stores, unless the document asks for its
// fields to be updated or [WithUpdatedFields] does: then PAGEREF, REF, SEQ, TOC
// and INDEX are computed as well. A locked field always shows its stored
// result. A value that depends on where things land makes layout run again, at
// most five times; a layout that has not settled by then is returned as the
// last run made it, with the note "layout.fields-unsettled".
//
// # Geometry
//
// All positions are [Length] values, whole numbers of a fixed unit, measured
// from the top left corner of the page with y growing downwards. Only integer
// arithmetic is used, so a document lays out the same on every platform.
//
// # Fonts
//
// Layout uses only the fonts it is given: those added to a [Fonts] set, those
// embedded in the document when [WithEmbeddedFonts] asks for them, and those
// installed on the system when [Fonts.AddSystem] is called.
//
// # Concurrency
//
// A Fonts set that is no longer being added to, and a document that is not being
// edited, may be used by several layouts at once. A [Result] is not changed
// after it is returned.
package layout
