// Package testdoc builds documents for tests.
package testdoc

import (
	"testing"

	"recursiveai.org/go/onedocument/document"
)

const nsW = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"

// Embedding returns a document whose text asks for the family "Fancy", which
// it embeds as the font given, not obfuscated.
func Embedding(t testing.TB, font []byte) *document.Document {
	t.Helper()
	d := document.New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	p, err := body.AddParagraph("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Node().AppendXML(`<r xmlns="` + nsW + `" xmlns:w="` + nsW + `"><rPr><rFonts w:ascii="Fancy" w:hAnsi="Fancy"/></rPr><t>text</t></r>`); err != nil {
		t.Fatal(err)
	}
	main := d.Package().Part("/word/document.xml")
	if main == nil {
		t.Fatal("no main part")
	}
	const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	data, err := d.Package().Add("/word/fonts/font1.ttf", "application/x-font-ttf", font)
	if err != nil {
		t.Fatal(err)
	}
	table, err := d.Package().Add("/word/fontTable.xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.fontTable+xml",
		[]byte(`<w:fonts xmlns:w="`+nsW+`" xmlns:r="`+rel+`"><w:font w:name="Fancy"><w:embedRegular r:id="rId1"/></w:font></w:fonts>`))
	if err != nil {
		t.Fatal(err)
	}
	of, err := table.Relationships()
	if err != nil {
		t.Fatal(err)
	}
	of.Add(rel+"/font", data)
	rels, err := main.Relationships()
	if err != nil {
		t.Fatal(err)
	}
	rels.Add(rel+"/fontTable", table)
	return d
}
