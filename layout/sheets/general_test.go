package sheets

import (
	"context"
	"testing"

	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// General shows the digits that fit on the screen. At 144 pixels to the inch a
// column of 95 pixels has 88 beside its padding, eight digits of 11, though
// the printed room without the padding of the page holds less than eight.
func TestGeneralDigits(t *testing.T) {
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Test")); err != nil {
		t.Fatal(err)
	}
	w := spreadsheet.New()
	s, err := w.AddSheet("Data")
	if err != nil {
		t.Fatal(err)
	}
	s.Cell("A1").SetNumber(536870912)
	b := newBuilder(context.Background(), w, config{fonts: fonts, display: 150})
	c := s.Cell("A1")
	room := b.screen.across(95) - padLeft - padRight
	got, err := b.display(c, b.style(c.StyleIndex()), room)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.runs) != 1 || got.runs[0].text != "5.37E+08" {
		t.Errorf("shows %+v, want 5.37E+08", got.runs)
	}
}
