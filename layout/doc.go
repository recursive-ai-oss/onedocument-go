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
// footers, lists, tables and the rules that decide where pages break. The
// result is a tree of [Page], [Line] and [Table] values that leads back to the
// document it came from. Footnotes, endnotes, floating objects, equations and
// fields that depend on the page are not laid out; stored field results are
// shown, and what was left out is listed in [Result.Notes].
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
