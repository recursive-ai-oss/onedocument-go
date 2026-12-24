package spreadsheet_test

import (
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// A string shown by many cells is written for each, so their total is bounded.
func TestTextOfManyCellsIsBounded(t *testing.T) {
	wb := spreadsheet.New(spreadsheet.WithLimits(diag.Limits{MaxPartSize: 1 << 20}))
	s := wb.SheetAt(0)
	long := strings.Repeat("a", 30_000)
	for i := range 20 {
		s.CellAt(i+1, 1).SetString(long)
	}
	var limit *diag.LimitError
	if _, err := wb.ExtractText(); !errors.As(err, &limit) || limit.Limit != "MaxPartSize" {
		t.Fatal(err)
	}
}
