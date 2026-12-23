package sheets_test

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/sheets"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// Only text that reaches the edge of its cell is clipped.
func TestClipOnlyWhereTextReachesIt(t *testing.T) {
	w, _ := workbook(t)
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.BuildOutlined("Calibri")); err != nil {
		t.Fatal(err)
	}
	s := w.Sheet("Sheet1")
	clips := func() int {
		d, err := sheets.Paint(w, render.WithFonts(fonts))
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, p := range d.Pages {
			for _, it := range p.List.All() {
				if it.Kind == onerender.ItemPushClipPath {
					n++
				}
			}
		}
		return n
	}
	before := clips()
	s.Cell("A5").SetString("ab")
	if n := clips(); n != before {
		t.Errorf("a text that fits added %d clips", n-before)
	}
	s.Cell("A6").SetString(strings.Repeat("much too long ", 20))
	s.Cell("B6").SetNumber(1)
	if n := clips(); n != before+1 {
		t.Errorf("a text that is cut off added %d clips, want 1", n-before)
	}
}

// A cell is named in the file only when a link leads to it.
func TestOnlyLinkedCellsAreNamed(t *testing.T) {
	w, fonts := workbook(t)
	s := w.Sheet("Sheet1")
	for _, ref := range []string{"A5", "A6", "A7"} {
		s.Cell(ref).SetString("text")
	}
	names := func() []string {
		d, err := sheets.Paint(w, render.WithFonts(fonts))
		if err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		if err := d.WritePDF(&b, render.PDFOptions{Uncompressed: true}); err != nil {
			t.Fatal(err)
		}
		return regexp.MustCompile(`\(1\.\d+\.\d+\)`).FindAllString(b.String(), -1)
	}
	if n := names(); len(n) != 0 {
		t.Errorf("without links the file names %v", n)
	}
	ref, err := spreadsheet.ParseRange("A5")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetHyperlink(spreadsheet.Hyperlink{Range: ref, Location: "Sheet1!A7"}); err != nil {
		t.Fatal(err)
	}
	n := names()
	if len(n) == 0 {
		t.Fatal("the target of a link has no name")
	}
	for _, name := range n {
		if name != "(1.7.1)" {
			t.Errorf("the file names %s", name)
		}
	}
}
