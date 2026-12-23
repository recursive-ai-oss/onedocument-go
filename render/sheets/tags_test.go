package sheets_test

import (
	"bytes"
	"fmt"
	"regexp"
	"testing"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/sheets"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// The cells of a row share the element of their row and of their table.
func TestCellsShareTableElements(t *testing.T) {
	w, fonts := workbook(t)
	s := w.Sheet("Sheet1")
	const rows = 80
	for row := 3; row <= 3+rows; row++ {
		s.Cell(fmt.Sprintf("A%d", row)).SetString(fmt.Sprintf("item %d", row))
		s.Cell(fmt.Sprintf("B%d", row)).SetNumber(float64(row))
	}
	table, err := spreadsheet.ParseRange(fmt.Sprintf("A3:B%d", 3+rows))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTable("Items", table, spreadsheet.TableOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHyperlink(spreadsheet.Hyperlink{Range: table, URL: "https://example.com/"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPrintTitles(1, 3, 0, 0); err != nil {
		t.Fatal(err)
	}
	d, err := sheets.Paint(w, render.WithFonts(fonts))
	if err != nil {
		t.Fatal(err)
	}
	tags := 0
	for _, p := range d.Pages {
		for _, it := range p.List.All() {
			if it.Kind == onerender.ItemBeginTag {
				tags++
			}
		}
	}
	// An element for each cell and its link, and few beside: not three or
	// more for each cell.
	if cells, most := 2*(rows+1)+2, 2*(2*rows+4)+(rows+2)+2*len(d.Pages)+4; len(d.Pages) < 2 || tags > most {
		t.Errorf("%d pages, %d tags for %d cells, at most %d expected", len(d.Pages), tags, cells, most)
	}
	var b bytes.Buffer
	if err := d.WritePDF(&b, render.PDFOptions{Uncompressed: true}); err != nil {
		t.Fatal(err)
	}
	// Every cell printed is in the structure once, repeated titles included.
	if n := len(regexp.MustCompile(`/S ?/T[DH]\b`).FindAllString(b.String(), -1)); n != 2*(rows+1)+2 {
		t.Errorf("%d data cells in the structure, want %d", n, 2*(rows+1)+2)
	}
}
