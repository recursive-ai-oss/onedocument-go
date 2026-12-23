// Package rtf reads and writes Rich Text Format (RTF 1.9.1) at the level of
// its syntax, and handles the forms RTF takes in mail.
//
// The syntax tree keeps every byte:
//
//	file, err := rtf.Parse([]byte(`{\rtf1 Hello}`))
//	if err != nil {
//		return err
//	}
//	fmt.Println(len(file.Bytes()))
//
// [Scanner] splits a file into tokens and [Parse] arranges them in the tree of
// groups; every byte of the input belongs to one token, so a [File] written
// back without a change is the input. [Writer] writes new RTF with the
// escaping the format needs.
//
// [Encapsulate] and [Deencapsulate] carry HTML or plain text inside RTF
// ([MS-OXRTFEX]), and [Compress] and [Decompress] read and write compressed
// RTF ([MS-OXRTFCP]).
//
// The package does not depend on the document model. To show RTF as HTML use
// the rtfhtml package below this one, and to read it into a document or write
// a document as RTF use rtfdoc.
//
// Input is untrusted: nesting, sizes and counts are bounded by [diag.Limits].
package rtf
