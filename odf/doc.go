// Package odf reads and edits OpenDocument files (OASIS OpenDocument 1.2 to
// 1.4): the package or flat XML document, its manifest, metadata and styles.
//
// Changing an OpenDocument file without converting it. Close a package that
// OpenFile opened.
//
//	pkg, err := odf.OpenFile("in.odt")
//	if err != nil {
//		return err
//	}
//	defer pkg.Close()
//	if err := pkg.SaveFile("copy.odt"); err != nil {
//		return err
//	}
//
// It is the common ground of the three kinds of document and links none of
// their models. The conversions live in subpackages, one per kind: package
// odt turns a text document into a [recursiveai.org/go/onedocument/document.Document]
// and back.
//
// Editing is lossless. A package saved without changes copies every entry with
// its stored bytes; a part whose tree was edited is written from the tree,
// which keeps unknown elements, attributes, prefixes and order.
//
// Part 2 of the specification describes packages and Part 3 the XML.
package odf
