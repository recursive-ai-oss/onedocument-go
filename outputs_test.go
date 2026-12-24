package onedocument_test

import (
	"archive/zip"
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// lossesOf opens data, writes it in the format and gives the output and the
// codes of what was lost.
func lossesOf(t *testing.T, data []byte, to format.Format) ([]byte, []string) {
	t.Helper()
	f, err := onedocument.OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var b bytes.Buffer
	report, err := f.Write(&b, to)
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	if report != nil {
		for _, l := range report.Losses() {
			codes = append(codes, l.Code)
		}
	}
	return b.Bytes(), codes
}

func names(t *testing.T, codes []string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !slices.Contains(codes, w) {
			t.Errorf("no loss %s in %q", w, codes)
		}
	}
}

func TestPagesNameWhatTheyDoNotShow(t *testing.T) {
	doc := wordFile(t, `<w:p><w:r><w:t>shown</w:t></w:r><w:r><w:rPr><w:vanish/></w:rPr><w:t>unseen</w:t></w:r></w:p>`)
	_, codes := lossesOf(t, doc, format.PDF)
	names(t, codes, "pdf.hidden-text")

	p := presentation.New()
	s, err := p.AddSlide(p.Layout("Blank"))
	if err != nil {
		t.Fatal(err)
	}
	hidden, err := p.AddSlide(p.Layout("Blank"))
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		s.SetNotesText("say this"), s.AddComment(presentation.Comment{Author: "Ann", Text: "why"}), hidden.SetHidden(true),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AddChart(chart.Spec{Categories: chart.Texts("a"), Series: []chart.SeriesSpec{{Values: chart.Numbers(1)}}},
		presentation.Rect{Width: 3000000, Height: 2000000}); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := p.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	_, codes = lossesOf(t, b.Bytes(), format.PDF)
	names(t, codes, "pdf.comments", "pdf.speaker-notes", "pdf.hidden-slides")
	_, codes = lossesOf(t, b.Bytes(), format.HTML)
	names(t, codes, "html.graphic-frames")
	_, codes = lossesOf(t, b.Bytes(), format.Markdown)
	names(t, codes, "markdown.graphic-frames")
	_, codes = lossesOf(t, b.Bytes(), format.Text)
	names(t, codes, "text.comments")
}

func TestSheetOutputsNameWhatTheyDoNotHold(t *testing.T) {
	wb := spreadsheet.New()
	s := wb.Sheet("Sheet1")
	s.Cell("A1").SetString("shown")
	s.Cell("A2").SetString("unseen")
	for row := range s.Rows() {
		if row.Number() == 2 {
			if err := row.SetHidden(true); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, err := range []error{
		s.SetPageSetup(spreadsheet.PageSetup{Header: "&CDraft"}), s.SetComment(spreadsheet.Ref{Row: 1, Column: 1}, "Ann", "why"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	var b bytes.Buffer
	if _, err := wb.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	for to, want := range map[format.Format][]string{
		format.PDF:      {"pdf.comments", "pdf.hidden"},
		format.HTML:     {"html.headers-footers"},
		format.Markdown: {"markdown.headers-footers"},
		format.CSV:      {"loss.headers-footers"},
		format.Text:     {"text.headers-footers", "text.comments"},
	} {
		_, codes := lossesOf(t, b.Bytes(), to)
		names(t, codes, want...)
	}
}

// The older form of alternate content is empty in some files, or lacks the text
// boxes of the newer one.
func TestODTKeepsBoxesTheFallbackLacks(t *testing.T) {
	for _, fallback := range []string{"", `<w:pict/>`} {
		box := wpsBox(`<w:p><w:r><w:t>boxed</w:t></w:r></w:p>`)
		box = strings.TrimSuffix(strings.TrimPrefix(box, "<w:r>"), "</w:r>")
		doc := wordFile(t, `<w:p><w:r><mc:AlternateContent xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"><mc:Choice xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape" Requires="wps">`+
			box+`</mc:Choice><mc:Fallback>`+fallback+`</mc:Fallback></mc:AlternateContent></w:r></w:p>`)
		out, _ := lossesOf(t, doc, format.ODT)
		if n := strings.Count(content(t, out), "boxed"); n != 1 {
			t.Errorf("fallback %q: the box is written %d times", fallback, n)
		}
	}
}

func content(t *testing.T, odt []byte) string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(odt), int64(len(odt)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := z.Open("content.xml")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
