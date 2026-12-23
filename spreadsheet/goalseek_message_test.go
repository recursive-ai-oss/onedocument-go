package spreadsheet_test

import (
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// The error of a goal seek that cannot start says why once.
func TestGoalSeekMessage(t *testing.T) {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	_, err := wb.GoalSeek(s.Cell("A1"), 1, s.Cell("B1"), spreadsheet.GoalSeekOptions{})
	if !errors.Is(err, spreadsheet.ErrGoalTarget) || !errors.Is(err, diag.ErrInvalid) {
		t.Fatal(err)
	}
	var located *diag.Error
	if !errors.As(err, &located) {
		t.Fatal(err)
	}
	if m := err.Error(); strings.Count(m, "needs a formula") != 1 || strings.Count(m, "onedocument:") != 1 {
		t.Error(m)
	}
	if !strings.HasPrefix(spreadsheet.ErrGoalInput.Error(), "onedocument: ") {
		t.Error(spreadsheet.ErrGoalInput)
	}
}
