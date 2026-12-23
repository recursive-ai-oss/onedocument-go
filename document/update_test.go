package document_test

import (
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/document"
	pager "recursiveai.org/go/onedocument/layout/pages"
)

func field(instr, result string) string {
	return `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> ` + instr +
		` </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>` + result +
		`</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
}

func ExampleDocument_UpdateFields() {
	d := document.New()
	body, _ := d.Body()
	for range 2 {
		p, _ := body.AddParagraph("Figure ")
		p.AddField("SEQ Figure", "?")
	}
	report, _ := d.UpdateFields(document.UpdateOptions{Paginate: func(d *document.Document) (document.Pages, error) {
		return pager.Layout(d)
	}})
	text, _ := d.ExtractText()
	fmt.Println(report.Updated, strings.Fields(text))
	// Output: 2 [Figure 1 Figure 2]
}

// Without a layout, what depends on pages is left and reported.
func TestUpdateFieldsWithoutPages(t *testing.T) {
	d := open(t, parts(t, map[string]string{"body": `<w:p>` + field("NUMPAGES", "9") + field("TOC", "old") + `</w:p>`}))
	report, err := d.UpdateFields(document.UpdateOptions{})
	if err != nil || len(report.Skipped) != 2 || report.Updated != 0 {
		t.Fatal(report, err)
	}
}
