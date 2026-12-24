package spreadsheet_test

import (
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/spreadsheet"
)

// Columns inserted just right of a validation or a conditional format take its
// rules, as rows inserted just below do.
func TestInsertColumnsBesideRules(t *testing.T) {
	for _, c := range []struct {
		at   int
		want string
	}{
		{6, "C1:G3"}, // just right of E
		{4, "C1:G3"}, // inside
		{3, "E1:G3"}, // just left of C
		{7, "C1:E3"}, // one column away
	} {
		w := spreadsheet.New()
		s := w.SheetAt(0)
		area, err := spreadsheet.ParseRange("C1:E3")
		must(t, err)
		must(t, s.AddValidation(spreadsheet.Validation{Ranges: []spreadsheet.Range{area}, Type: "whole", Formula1: "1", Formula2: "10"}))
		must(t, s.AddConditionalFormat([]spreadsheet.Range{area}, spreadsheet.ConditionalRule{Type: "cellIs", Operator: "greaterThan", Formulas: []string{"5"}}))
		must(t, s.InsertColumns(c.at, 2))
		s = reopen(t, w).SheetAt(0)
		want := "[" + c.want + "]"
		if v, f := fmt.Sprint(s.Validations()[0].Ranges), fmt.Sprint(s.ConditionalFormats()[0].Ranges); v != want || f != want {
			t.Errorf("two columns at %d: validation %s, conditional format %s, want %s", c.at, v, f, want)
		}
	}
}
