// Package document reads, edits, creates and writes word-processing documents
// (DOCX, DOCM, DOTX and DOTM; ECMA-376 WordprocessingML, Transitional and
// Strict).
//
// Close a Document that OpenFile opened. Parts are read as they are used, so it
// must stay open until the last read or save.
//
//	doc, err := document.OpenFile("report.docx")
//	if err != nil {
//		return err
//	}
//	defer doc.Close()
//	body, err := doc.Body()
//	if err != nil {
//		return err
//	}
//	for p := range body.Paragraphs() {
//		fmt.Println(p.Text())
//	}
//
// # Model
//
// A [Document] is a set of stories: the body, headers, footers, footnotes,
// endnotes, comments and text boxes. A [Story] is a sequence of blocks,
// paragraphs ([Paragraph]) and tables ([Table]); a paragraph holds runs
// ([Run]), and a run holds items such as text, tabs, breaks and drawings
// ([Item]). Sections ([Section]) divide the body and say which headers and
// footers its pages show.
//
// These types are views: small values over the XML of the parts, not copies of
// it. Editing through them changes only what it must. Markup the package does
// not know stays where it was, parts that were not edited are written back byte
// for byte, and a part is parsed only when something needs it.
//
// # Formatting
//
// Every formatted object has two faces. Direct formatting ([RunProperties],
// [ParagraphProperties]) is what the object itself states; each property is an
// [Opt] that is either set or not. Resolved formatting ([RunFormat],
// [ParagraphFormat]) is what results from the document defaults, table styles,
// list levels, paragraph and character styles and direct formatting together,
// as Word combines them. Resolved values are cached until the document is
// edited.
//
// # What stands beside the text
//
// Fields ([Field]), bookmarks ([Bookmark]), links ([Link]), footnotes and
// endnotes, comments ([Comment]), content controls ([ContentControl]), editing
// protection ([Protection]) and settings ([Settings]) are views of the same
// kind. Removing content takes with it the notes and comments that only it
// referred to, and leaves no half of a field, a range or a reference behind.
// Fields are not evaluated: they show the result the file stores.
//
// # Concurrency
//
// A Document may be read by several goroutines at once, but not while one of
// them edits it.
package document
