package sheets_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/sheets"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func workbook(t testing.TB) (*spreadsheet.Workbook, *layout.Fonts) {
	t.Helper()
	fonts := layout.NewFonts()
	if err := fonts.Add(testFont("Calibri")); err != nil {
		t.Fatal(err)
	}
	w := spreadsheet.New()
	s := w.Sheet("Sheet1")
	s.Cell("A1").SetString("Name")
	s.Cell("A2").SetString("pears")
	return w, fonts
}

func TestPaint(t *testing.T) {
	w, fonts := workbook(t)
	d, err := sheets.Paint(w, render.WithFonts(fonts))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Pages) != 1 || d.Report.PageCount != 1 {
		t.Fatalf("%d pages", len(d.Pages))
	}
	var b bytes.Buffer
	if err := d.WritePDF(&b, render.PDFOptions{Uncompressed: true}); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"Table", "TR", "TD"} {
		if !strings.Contains(b.String(), "/S /"+role) && !strings.Contains(b.String(), "/S/"+role) {
			t.Errorf("no %s in the structure", role)
		}
	}
}

// A workbook with nothing to print is one blank Letter page.
func TestPaintNothing(t *testing.T) {
	d, err := sheets.Paint(spreadsheet.New())
	if err != nil {
		t.Fatal(err)
	}
	if w, h := d.Size(0, 72); len(d.Pages) != 1 || w != 612 || h != 792 {
		t.Errorf("%d pages of %d by %d", len(d.Pages), w, h)
	}
}

func ExamplePaint() {
	fonts := layout.NewFonts()
	if err := fonts.Add(testFont("Calibri")); err != nil {
		fmt.Println(err)
		return
	}
	w := spreadsheet.New()
	w.Sheet("Sheet1").Cell("A1").SetString("Total")
	d, err := sheets.Paint(w, render.WithFonts(fonts))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(len(d.Pages))
	// Output: 1
}
