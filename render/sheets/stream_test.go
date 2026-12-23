package sheets_test

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/internal/pagesink"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/sheets"
)

// Pages written as they are painted, each list serving the next page, make the
// file that the finished pages make.
func TestStreamedPagesMatch(t *testing.T) {
	w, fonts := workbook(t)
	s := w.Sheet("Sheet1")
	// Pages that hold less and less, so that a list still holding something of
	// the page before would show.
	for row := 3; row <= 150; row++ {
		for column := range 1 + (150-row)/40 {
			s.Cell(fmt.Sprintf("%c%d", 'A'+column, row)).SetString(fmt.Sprintf("cell %d %d", row, column))
		}
	}
	var streamed, buffered bytes.Buffer
	sink := &pagesink.PDF{W: &streamed, Options: render.PDFOptions{}}
	if _, err := sheets.PaintContext(pagesink.WithPDF(context.Background(), sink), w, render.WithFonts(fonts)); err != nil {
		t.Fatal(err)
	}
	d, err := sheets.Paint(w, render.WithFonts(fonts))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.WritePDF(&buffered, render.PDFOptions{}); err != nil {
		t.Fatal(err)
	}
	if !sink.Done || len(d.Pages) < 3 || !bytes.Equal(streamed.Bytes(), buffered.Bytes()) {
		t.Errorf("%d pages, streamed %v: %d and %d bytes", len(d.Pages), sink.Done, streamed.Len(), buffered.Len())
	}
}
