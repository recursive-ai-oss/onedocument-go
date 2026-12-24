package document_test

import (
	"fmt"
	"slices"
	"testing"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/textops"
)

// sameText extracts the text twice: from a document just opened, whose body is
// read as it streams, and from one already parsed. Text, defects and errors
// must not tell them apart.
func sameText(t testing.TB, data []byte, opts ...textops.ExtractOption) string {
	t.Helper()
	extract := func(parse bool) string {
		d, err := document.OpenBytes(data)
		if err != nil {
			return "open: " + err.Error()
		}
		if parse {
			_, _ = d.Body()
		}
		text, err := d.ExtractText(opts...)
		return fmt.Sprintf("%q %v %v", text, err, slices.Clone(d.Defects()))
	}
	streamed, parsed := extract(false), extract(true)
	if streamed != parsed {
		t.Errorf("a document just opened gives\n%s\nand a parsed one\n%s", streamed, parsed)
	}
	return streamed
}

var streamBodies = []string{
	`<w:p><w:r><w:t>one</w:t><w:tab/><w:t xml:space="preserve"> two &amp; &#x263a;</w:t><w:br/><w:t><![CDATA[<c>]]></w:t></w:r></w:p><w:p/><w:p></w:p>`,
	`<w:p><w:pPr><w:rPr><w:del w:id="1"/></w:rPr></w:pPr><w:r><w:t>joined </w:t></w:r></w:p><w:p><w:r><w:t>here</w:t><w:cr/><w:noBreakHyphen/><w:ptab/><w:softHyphen/><w:sym w:char="41"/></w:r></w:p>`,
	`<w:p><w:hyperlink><w:pPr><w:rPr><w:del/></w:rPr></w:pPr><w:r><w:t>link</w:t></w:r></w:hyperlink><w:ins><w:r><w:t> in</w:t></w:r></w:ins><w:del><w:r><w:t>gone</w:t></w:r></w:del><w:moveFrom><w:r><w:t>moved</w:t></w:r></w:moveFrom></w:p>`,
	`<w:sdt><w:sdtPr><w:p/></w:sdtPr><w:sdtContent><w:p><w:sdt><w:sdtContent><w:r><w:t>control</w:t></w:r></w:sdtContent><w:sdtContent><w:r><w:t>second</w:t></w:r></w:sdtContent></w:sdt></w:p></w:sdtContent></w:sdt><w:sdt><w:p/></w:sdt>`,
	`<w:p><w:r><w:fldChar w:fldCharType="begin"/><w:instrText>PAGE</w:instrText><w:t>code</w:t><w:tab/><w:fldChar w:fldCharType="separate"/><w:t>7</w:t></w:r></w:p><w:p><w:r><w:t>still</w:t><w:fldChar w:fldCharType="end"/></w:r></w:p>`,
	`<w:tbl><w:tblPr/><w:tr><w:tc><w:p><w:r><w:t>a</w:t></w:r></w:p><w:p><w:r><w:t>b</w:t><w:br/></w:r></w:p></w:tc><w:tc/><w:sdt><w:sdtContent><w:tc><w:tbl><w:p/><w:tr><w:tc><w:p><w:r><w:t>inner</w:t></w:r></w:p></w:tc></w:tr></w:tbl><w:p/></w:tc></w:sdtContent></w:sdt></w:tr><w:p><w:r><w:t>stray</w:t></w:r></w:p><w:tr/></w:tbl><w:sectPr/>`,
	`<w:p><x:box><w:r><w:t>ignored</w:t></w:r></x:box><w:r><x:t>no</x:t><w:t>yes<x:b>nested</x:b></w:t></w:r></w:p>`,
	`<w:p><w:r><w:footnoteReference w:id="1"/><w:t>noted</w:t></w:r></w:p>`,
	`<w:p><w:r><w:commentReference w:id="9"/><w:t>nowhere</w:t></w:r></w:p>`,
	`<w:p><w:r><mc:AlternateContent><mc:Choice Requires="wps"><w:t>new</w:t></mc:Choice><mc:Fallback><w:t>old</w:t></mc:Fallback></mc:AlternateContent></w:r></w:p>`,
	`<w:p><w:r><w:ruby><w:rt><w:r><w:t>guide</w:t></w:r></w:rt><w:rubyBase><w:r><w:t>base</w:t></w:r></w:rubyBase></w:ruby></w:r></w:p>`,
	`<w:p><w:r><w:t>unclosed</w:t></w:r>`,
}

func TestTextOfUnparsedBody(t *testing.T) {
	for _, body := range streamBodies {
		content := map[string]string{"body": body,
			"header":    `<w:p><w:r><w:t>head</w:t></w:r></w:p>`,
			"footnotes": `<w:footnote w:id="1"><w:p><w:r><w:t>foot</w:t></w:r></w:p></w:footnote>`}
		sameText(t, parts(t, content))
		sameText(t, parts(t, map[string]string{"body": body}))
		sameText(t, parts(t, content), textops.WithoutHeadersFooters(), textops.WithoutNotes())
	}
}

func FuzzTextOfUnparsedBody(f *testing.F) {
	for _, body := range streamBodies {
		f.Add(body)
	}
	f.Fuzz(func(t *testing.T, body string) {
		if len(body) > 1<<14 {
			return
		}
		sameText(t, parts(t, map[string]string{"body": body}))
	})
}
