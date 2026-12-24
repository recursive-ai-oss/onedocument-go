package sheets_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/layout/sheets"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// One long string in very many cells is not set whole in every one of them.
func TestLongTextInManyCells(t *testing.T) {
	w, s := book(t)
	long := strings.Repeat("word ", 6000)
	for i := range 60 {
		s.Cell("A" + strconv.Itoa(i+1)).SetString(long)
	}
	r := render(t, w)
	if !slices.Contains(r.Notes, "layout.long-text") {
		t.Fatalf("notes %v", r.Notes)
	}
	// A cell is on every page its text reaches, so the cells are told apart.
	whole, cut := map[spreadsheet.Ref]bool{}, map[spreadsheet.Ref]bool{}
	for _, page := range r.Pages {
		for _, block := range page.Blocks {
			c, ok := block.Source.(*sheets.Cell)
			if !ok {
				continue
			}
			for _, l := range block.Lines {
				if len(l.Text) > 20_000 {
					whole[c.Ref] = true
				} else if len(l.Text) < 200 {
					cut[c.Ref] = true
				}
			}
		}
	}
	// The first 34 cells take what long text may, and the others begin it.
	if len(whole) != 34 || len(cut) != 26 {
		t.Errorf("%d cells whole and %d cut", len(whole), len(cut))
	}
}
