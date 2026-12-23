// Package pages turns word-processing documents into pages: where every line,
// table, rule and filled rectangle goes.
//
// Laying out a file:
//
//	m, err := document.OpenFile("report.docx")
//	if err != nil {
//		return err
//	}
//	defer m.Close()
//	result, err := pages.Layout(m)
//	if err != nil {
//		return err
//	}
//	fmt.Println(len(result.Pages))
//
// [Layout] lays out sections, columns, headers and footers, lists, tables,
// footnotes and endnotes, floating objects with the text that goes around them,
// text boxes, frames and watermarks, and the rules that decide where pages
// break. The result is a tree of [Page], [layout.Line], [Table] and [Float]
// values that leads back to the document it came from; the Source of a line is
// its document.Paragraph. Equations are set by package mathbox: their
// glyphs are runs of their line and their rules fills of the page. What was
// left out or approximated is listed in [Result.Notes].
//
// # Fields
//
// PAGE, NUMPAGES, SECTION, SECTIONPAGES, PAGEREF, NOTEREF, REF, STYLEREF and
// SEQ show the values of the layout, and SYMBOL its character where nothing is
// stored. A table of contents, an index or a table of authorities with no stored
// entries is built.
// Other fields show the result the document stores, unless the document asks
// for its fields to be updated or [WithUpdatedFields] does: then the fields
// [document.Document.UpdateFields] lists are computed, and tables of contents
// indexes and tables of authorities built anew. A locked field always shows its stored
// result. A value that depends on where things land makes layout run again, at
// most five times; a layout that has not settled by then is returned as the
// last run made it, with the note "layout.fields-unsettled".
//
// # Fonts and concurrency
//
// Layout uses the fonts of [WithFonts], or else those of the system, and,
// unless [WithoutEmbeddedFonts], those the document embeds. A document that is not being edited may be laid
// out by several goroutines at once. A [Result] is not changed after it is
// returned.
package pages
