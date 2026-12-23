package onedocument_test

import (
	"bytes"
	"context"
	"runtime"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/render"
)

func opened(t *testing.T, body string) *onedocument.File {
	t.Helper()
	return openedWith(t, body, "", false)
}

// openedWith is a document with a footer, when one is given, whose fields are
// computed when update is set.
func openedWith(t *testing.T, body, footer string, update bool, header ...string) *onedocument.File {
	t.Helper()
	d := document.New()
	s, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Node().PrependXML(body); err != nil {
		t.Fatal(err)
	}
	if footer != "" {
		sections, err := d.Sections()
		if err != nil {
			t.Fatal(err)
		}
		story, err := sections[0].AddFooter(document.DefaultHeader)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := story.Node().PrependXML(footer); err != nil {
			t.Fatal(err)
		}
	}
	if len(header) > 0 {
		if _, err := d.Styles().AddBuiltIn("heading 1"); err != nil {
			t.Fatal(err)
		}
		sections, err := d.Sections()
		if err != nil {
			t.Fatal(err)
		}
		story, err := sections[0].AddHeader(document.DefaultHeader)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := story.Node().PrependXML(header[0]); err != nil {
			t.Fatal(err)
		}
	}
	if update {
		if err := d.SetSettings(document.SettingsProperties{UpdateFields: document.Set(true)}); err != nil {
			t.Fatal(err)
		}
	}
	var b bytes.Buffer
	if _, err := d.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Test")); err != nil {
		t.Fatal(err)
	}
	f, err := onedocument.OpenBytes(b.Bytes(), onedocument.WithFonts(fonts))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

const runProps = `<w:rPr><w:rFonts w:ascii="Test" w:hAnsi="Test"/></w:rPr>`

func textRun(s string) string {
	return `<w:r>` + runProps + `<w:t xml:space="preserve">` + s + `</w:t></w:r>`
}

func simpleField(code string) string {
	return `<w:fldSimple w:instr="` + code + `">` + textRun("0") + `</w:fldSimple>`
}

// pageOfPages is the footer "Page 1 of 20".
func pageOfPages() string {
	return `<w:p>` + textRun("Page ") + simpleField("PAGE") + textRun(" of ") + simpleField("NUMPAGES") + `</w:p>`
}

func paragraphs(n int) string {
	return strings.Repeat(`<w:p>`+textRun(strings.Repeat("some words of a line ", 12))+`</w:p>`, n)
}

// Writing a PDF file takes the pages as they are made. What is written is the
// same as painting them all and then writing them.
func TestPDFWrittenByThePage(t *testing.T) {
	cell := func(s string) string { return `<w:tc><w:p>` + textRun(s) + `</w:p></w:tc>` }
	table := `<w:tbl><w:tblGrid><w:gridCol w:w="3000"/><w:gridCol w:w="3000"/></w:tblGrid><w:tr><w:trPr><w:tblHeader/></w:trPr>` +
		cell("head") + cell("head") + `</w:tr>` + strings.Repeat(`<w:tr>`+cell("left")+cell("right")+`</w:tr>`, 120) + `</w:tbl>`
	links := `<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:hyperlink w:anchor="end">` + textRun("to the end") + `</w:hyperlink></w:p>`
	marked := `<w:p><w:bookmarkStart w:id="1" w:name="end"/>` + textRun("the end") + `<w:bookmarkEnd w:id="1"/></w:p>`
	field := func(code string) string {
		return `<w:p><w:fldSimple w:instr="` + code + `">` + textRun("0") + `</w:fldSimple></w:p>`
	}
	section := `<w:p><w:pPr><w:sectPr/></w:pPr></w:p>`
	// Each reference is to a paragraph on a page given out before the field is
	// met, or after it.
	refs := `<w:p>` + textRun("see ") + simpleField("PAGEREF end") + textRun(" ") + simpleField(`PAGEREF end \p`) +
		textRun(" ") + simpleField("SECTIONPAGES") + `</w:p>`
	// The roman numeral of the count is far wider than the "I" first assumed,
	// which adds pages, so that a third pass is needed.
	grows := `<w:p>` + strings.Repeat(simpleField(`NUMPAGES \* ROMAN`)+textRun(" "), 800) + `</w:p>`
	for name, c := range map[string]struct {
		body, footer string
		update       bool
	}{
		"one pass":                   {body: links + paragraphs(100) + table + field("PAGE") + marked},
		"a count of pages":           {body: field("NUMPAGES") + paragraphs(100)},
		"a count of pages met later": {body: paragraphs(100) + section + field("NUMPAGES") + paragraphs(30)},
		"page of pages":              {body: links + paragraphs(100) + table + marked, footer: pageOfPages()},
		"references":                 {body: refs + paragraphs(100) + section + marked + paragraphs(60) + refs, footer: pageOfPages(), update: true},
		"a count that grows":         {body: grows + paragraphs(60), footer: pageOfPages()},
	} {
		f := openedWith(t, c.body, c.footer, c.update)
		painted, err := f.Paint(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var want, got bytes.Buffer
		if err := painted.WritePDF(&want, render.PDFOptions{}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(&got, format.PDF); err != nil {
			t.Fatal(err)
		}
		if len(painted.Pages) < 3 || !bytes.Equal(got.Bytes(), want.Bytes()) {
			t.Errorf("%s: %d pages, %d bytes written, want %d", name, len(painted.Pages), got.Len(), want.Len())
		}
	}
}

func heap() int64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

// sampled is a context that looks at the heap now and then as it is asked
// whether it has ended, which layout and painting do as they go.
type sampled struct {
	context.Context
	calls int
	most  int64
}

func (s *sampled) Err() error {
	if s.calls++; s.calls%100 == 0 {
		s.most = max(s.most, heap())
	}
	return nil
}

type atEnd struct{ live int64 }

func (w *atEnd) Write(p []byte) (int, error) {
	if w.live == 0 {
		w.live = heap()
	}
	return len(p), nil
}

// Writing a long document as PDF holds neither what every paragraph was shaped
// into nor what every page was painted with.
func TestMemoryOfAPDFByThePage(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	for name, c := range map[string]struct {
		footer string
		header []string
	}{
		"one pass":              {},
		"page of pages":         {footer: pageOfPages()},
		"chapter in the header": {header: []string{`<w:p>` + simpleField("STYLEREF 1") + `</w:p>`}},
	} {
		t.Run(name, func(t *testing.T) { memoryByThePage(t, c.footer, c.header...) })
	}
}

func memoryByThePage(t *testing.T, footer string, header ...string) {
	measure := func(n int) (most, end int64, pages int) {
		body := paragraphs(n)
		if len(header) > 0 {
			// A chapter every twenty paragraphs.
			chapter := `<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr>` + textRun("Chapter") + `</w:p>`
			body = strings.Repeat(chapter+paragraphs(20), n/20)
		}
		f := openedWith(t, body, footer, false, header...)
		painted, err := f.Paint(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		pages = len(painted.Pages)
		painted = nil
		ctx, w := &sampled{Context: context.Background()}, &atEnd{}
		before := heap()
		if _, err := f.WriteContext(ctx, w, format.PDF); err != nil {
			t.Fatal(err)
		}
		return ctx.most - before, w.live - before, pages
	}
	most1, end1, pages1 := measure(500)
	most2, end2, pages2 := measure(2000)
	perParagraph, perPage := (most2-most1)/1500, (end2-end1)/int64(pages2-pages1)
	mostPerPage := (most2 - most1) / int64(pages2-pages1)
	t.Logf("%d bytes a paragraph and %d a page at most, %d a page at the end (%d and %d pages)",
		perParagraph, mostPerPage, perPage, pages1, pages2)
	if mostPerPage > 130<<10 {
		t.Errorf("%d bytes a page while the file is made", mostPerPage)
	}
	if perParagraph > 14<<10 {
		t.Errorf("%d bytes a paragraph while the file is made", perParagraph)
	}
	if perPage > 90<<10 {
		t.Errorf("%d bytes a page when the file is written", perPage)
	}
}

// A long table is not all laid out before its first row is placed.
func TestMemoryOfALongTable(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	measure := func(n int) int64 {
		cell := `<w:tc><w:p>` + textRun(strings.Repeat("some words of a line ", 6)) + `</w:p></w:tc>`
		f := opened(t, `<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/><w:tblLayout w:type="fixed"/></w:tblPr>`+
			`<w:tblGrid><w:gridCol w:w="4000"/><w:gridCol w:w="4000"/></w:tblGrid>`+
			strings.Repeat(`<w:tr>`+cell+cell+`</w:tr>`, n)+`</w:tbl>`)
		ctx := &sampled{Context: context.Background()}
		before := heap()
		if _, err := f.WriteContext(ctx, &atEnd{}, format.PDF); err != nil {
			t.Fatal(err)
		}
		return ctx.most - before
	}
	per := (measure(2000) - measure(500)) / 1500
	t.Logf("%d bytes a row at most", per)
	if per > 20<<10 {
		t.Errorf("%d bytes a row while the file is made", per)
	}
}
