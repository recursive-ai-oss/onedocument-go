package spreadsheet_test

import (
	"strconv"
	"testing"

	"recursiveai.org/go/onedocument/spreadsheet"
)

// Names are found without regard to case, and as they are after a change.
func TestLookupNameAfterChanges(t *testing.T) {
	w := spreadsheet.New()
	sheet := w.SheetAt(0).Name()
	find := func(name, scope, formula string) {
		t.Helper()
		if got, found := w.LookupName(name, scope); got.Formula != formula || found != (formula != "") {
			t.Errorf("%s of %q: %q", name, scope, got.Formula)
		}
	}
	find("total", "", "")
	ok(t, w.DefineName(spreadsheet.DefinedName{Name: "Total", Formula: "1"}))
	ok(t, w.DefineName(spreadsheet.DefinedName{Name: "total", Sheet: sheet, Formula: "2"}))
	find("TOTAL", "", "1")
	find("Total", sheet, "2")
	ok(t, w.DefineName(spreadsheet.DefinedName{Name: "TOTAL", Formula: "3"}))
	find("total", "", "3")

	// A lookup does not read the list of names again.
	for i := range 500 {
		ok(t, w.DefineName(spreadsheet.DefinedName{Name: "name_" + strconv.Itoa(i), Formula: "1"}))
	}
	if got := testing.AllocsPerRun(10, func() { w.LookupName("name_499", "") }); got > 50 {
		t.Errorf("%v allocations a lookup", got)
	}
}
