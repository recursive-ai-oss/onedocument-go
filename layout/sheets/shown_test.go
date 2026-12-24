package sheets_test

import (
	"slices"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/layout/sheets"
)

func TestFormulasWithoutValuesPrint(t *testing.T) {
	wb, s := book(t)
	s.Cell("A1").SetNumber(6)
	s.Cell("B1").SetFormula("A1*7")
	s.Cell("C1").SetFormula("YEAR(TODAY())")
	res := render(t, wb, sheets.WithTime(time.Date(1999, 5, 6, 0, 0, 0, 0, time.UTC)))
	if got, want := texts(res.Pages[0]), []string{"6", "42", "1999"}; !slices.Equal(got, want) {
		t.Errorf("texts = %q, want %q", got, want)
	}
	// The pages name the caller's sheet, not the copy that holds the results.
	if p := res.Pages[0].Source.(*sheets.Page); p.Sheet != s {
		t.Error("the page does not name the caller's sheet")
	}
	for _, b := range res.Pages[0].Blocks {
		if c, ok := b.Source.(*sheets.Cell); ok && c.Sheet != s {
			t.Errorf("cell %v does not name the caller's sheet", c.Ref)
		}
	}
}
