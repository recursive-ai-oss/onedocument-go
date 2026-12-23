package pages_test

import (
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/layout/pages"
)

// A long document: headings kept with the next, justified paragraphs of a few
// lines, a table now and then, on US Letter pages.
func BenchmarkLongDocument(b *testing.B) {
	var body strings.Builder
	text := strings.Repeat("Layout places every line of a long document on its page. ", 6)
	for i := range 2000 {
		if i%10 == 0 {
			body.WriteString(para("Heading "+strconv.Itoa(i), "<w:keepNext/>"))
		}
		if i%50 == 0 {
			body.WriteString("<w:tbl>")
			for range 10 {
				body.WriteString(row("", para("name", ""), para("a value of some length", ""), para("12.50", "")))
			}
			body.WriteString("</w:tbl>")
		}
		body.WriteString(para(text, `<w:jc w:val="both"/>`))
	}
	d := doc(b, body.String())
	f := fonts(b)
	b.ReportAllocs()
	count := 0
	for b.Loop() {
		r, err := pages.Layout(d, pages.WithFonts(f))
		if err != nil {
			b.Fatal(err)
		}
		count = len(r.Pages)
	}
	b.ReportMetric(float64(count), "pages")
}
