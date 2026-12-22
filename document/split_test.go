package document_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/document"
)

func lines(t testing.TB, d *document.Document) []string {
	t.Helper()
	var out []string
	for _, p := range paragraphs(t, d) {
		if s := p.Text(); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func ExampleDocument_SplitBefore() {
	d := document.New()
	body, _ := d.Body()
	for _, s := range []string{"one", "two", "three"} {
		body.AddParagraph(s)
	}
	// A new document starts with an empty paragraph, which is block 0.
	pieces, _ := d.SplitBefore(2)
	for _, p := range pieces {
		text, _ := p.ExtractText()
		fmt.Println(strings.Fields(text))
	}
	// Output:
	// [one]
	// [two three]
}

func ExampleDocument_SplitHeadings() {
	d := document.New()
	h, _ := d.Styles().AddBuiltIn("Heading 1")
	body, _ := d.Body()
	for _, s := range []string{"intro", "A", "text", "B"} {
		p, _ := body.AddParagraph(s)
		if len(s) == 1 {
			p.SetStyle(h.ID)
		}
	}
	pieces, _ := d.SplitHeadings(1)
	for _, p := range pieces {
		text, _ := p.ExtractText()
		fmt.Println(strings.Fields(text))
	}
	// Output:
	// [intro]
	// [A text]
	// [B]
}

func ExampleDocument_SplitSections() {
	d := document.New()
	body, _ := d.Body()
	body.AddParagraph("one section")
	pieces, _ := d.SplitSections()
	fmt.Println(len(pieces))
	// Output: 1
}

func TestSplitHoldsOnlyItsOwn(t *testing.T) {
	body := `<w:p><w:r><w:t>one</w:t></w:r><w:r><w:footnoteReference w:id="1"/></w:r></w:p>` +
		`<w:p><w:pPr><w:sectPr><w:headerReference w:type="default" r:id="rIdH"/></w:sectPr></w:pPr></w:p>` +
		`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> QUOTE </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>two</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>three</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p><w:sectPr/>`
	d := open(t, parts(t, map[string]string{"body": body,
		"header":    p("head"),
		"footnotes": `<w:footnote w:id="1">` + p("secret") + `</w:footnote>`}))
	pieces, err := d.SplitBefore(2, 3)
	if err != nil || len(pieces) != 3 {
		t.Fatal(len(pieces), err)
	}
	for i, want := range [][]string{{"one"}, {"two"}, {"three"}} {
		if got := lines(t, pieces[i]); !slices.Equal(got, want) {
			t.Errorf("piece %d: %q", i, got)
		}
		all := entries(t, save(t, pieces[i]))
		if !strings.Contains(all["word/header.xml"], "head") {
			t.Errorf("piece %d lost the header", i)
		}
		if !strings.Contains(all["word/document.xml"], "headerReference") {
			t.Errorf("piece %d does not refer to the header", i)
		}
		if i > 0 && strings.Contains(all["word/footnotes.xml"], "secret") {
			t.Errorf("piece %d keeps a note of another", i)
		}
		if strings.Contains(all["word/document.xml"], "fldChar") {
			t.Errorf("piece %d keeps half a field", i)
		}
	}
	if _, err := d.SplitBefore(9); err == nil {
		t.Error("no error for a block that is not there")
	}
}
