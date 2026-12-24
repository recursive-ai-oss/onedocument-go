package spreadsheet_test

import (
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// code is a number format code of n characters.
func code(n int) string { return `0"` + strings.Repeat("a", n-3) + `"` }

func TestNumberFormatCodeLength(t *testing.T) {
	w := spreadsheet.New()
	styles := w.Styles()
	if _, err := styles.Add(spreadsheet.Style{NumberFormat: code(spreadsheet.MaxNumberFormatLength)}); err != nil {
		t.Fatal(err)
	}
	too := code(spreadsheet.MaxNumberFormatLength + 1)
	if _, err := styles.Add(spreadsheet.Style{NumberFormat: too}); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("a cell format: %v", err)
	}
	if _, err := styles.AddDifferential(spreadsheet.DifferentialStyle{NumberFormat: too}); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("a differential format: %v", err)
	}
	// Characters outside the basic plane count twice.
	if _, err := styles.Add(spreadsheet.Style{NumberFormat: `0"` + strings.Repeat("\U0001F600", 126) + `"`}); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("255 UTF-16 code units: %v", err)
	}
}
