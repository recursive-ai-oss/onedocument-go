package pages_test

import (
	"bytes"
	"compress/zlib"
	"io"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/pages"
)

// What a reader of the PDF extracts is the text of the document: the letters of
// a ligature from its one glyph, and right-to-left text in the order it is
// written.
func TestExtraction(t *testing.T) {
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.BuildLigature("Calibri")); err != nil {
		t.Fatal(err)
	}
	d := document.New()
	body, _ := d.Body()
	for _, text := range []string{"fin", "\u05d0\u05d1\u05d2"} {
		if _, err := body.AddParagraph(text); err != nil {
			t.Fatal(err)
		}
	}
	painted, err := pages.Paint(d, render.WithFonts(fonts))
	if err != nil {
		t.Fatal(err)
	}
	var pdf bytes.Buffer
	if err := painted.WritePDF(&pdf, render.PDFOptions{Uncompressed: true}); err != nil {
		t.Fatal(err)
	}
	// The character maps of fonts are compressed whatever the options say.
	var streams strings.Builder
	for _, chunk := range bytes.Split(pdf.Bytes(), []byte("endstream")) {
		_, data, ok := bytes.Cut(chunk, []byte("stream\n"))
		if !ok {
			continue
		}
		if r, err := zlib.NewReader(bytes.NewReader(data)); err == nil {
			plain, _ := io.ReadAll(r)
			streams.Write(plain)
		} else {
			streams.Write(data)
		}
	}
	for _, want := range []string{
		"[<007B004F>] TJ",                // the ligature and "n"
		"<007B> <00660069>",              // the ligature reads as "fi"
		"/ActualText <FEFF05D005D105D2>", // alef, bet, gimel
	} {
		if !strings.Contains(streams.String(), want) {
			t.Errorf("no %s in %s", want, streams.String())
		}
	}
}
