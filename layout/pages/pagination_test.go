package pages_test

import (
	"bytes"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/layout/pages"
)

func complexField(instr, result string) string {
	return `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> ` + instr +
		` </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>` + result +
		`</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
}

// Page numbers come from a layout of the document as the update left it.
func TestUpdateFields(t *testing.T) {
	heading := func(text string) string {
		return `<w:p><w:pPr><w:pageBreakBefore/><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	body := `<w:p><w:r><w:t>before </w:t></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC \o "1-1" \h </w:instrText></w:r>` +
		`<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>stale</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r><w:r><w:t> after</w:t></w:r></w:p>` +
		heading("Alpha") + heading("Beta") +
		`<w:p>` + complexField("SEQ n \\* roman", "9") + complexField("SEQ n \\c", "9") + complexField("NUMPAGES", "9") + complexField("DATE", "then") +
		`</w:p>`
	d := doc(t, body)
	f := fonts(t)
	opts := document.UpdateOptions{Paginate: func(d *document.Document) (document.Pages, error) { return pages.Layout(d, pages.WithFonts(f)) }}
	var saved [2][]byte
	for i := range saved {
		report, err := d.UpdateFields(opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Skipped) != 1 || report.Skipped[0].Type != "DATE" {
			t.Errorf("skipped %v", report.Skipped)
		}
		var b bytes.Buffer
		if _, err := d.WriteTo(&b); err != nil {
			t.Fatal(err)
		}
		saved[i] = b.Bytes()
	}
	text, err := d.ExtractText()
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(strings.FieldsFunc(text, func(r rune) bool { return r == '\n' }), "|")
	if want := "before |Alpha\t2|Beta\t3| after|Alpha|Beta|i13then"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if !bytes.Equal(saved[0], saved[1]) {
		t.Error("updating again changes the file")
	}
	if n := len(d.Defects()); n != 0 {
		t.Error(d.Defects())
	}
}
