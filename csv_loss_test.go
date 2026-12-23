package onedocument_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// Fields that do not fit a worksheet are part of what a conversion reports as
// lost, and are listed once among the defects of the file.
func TestConvertReportsFieldsOffTheGrid(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "wide.csv")
	if err := os.WriteFile(in, []byte(strings.Repeat("1,", spreadsheet.MaxColumns)+"2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := onedocument.Convert(in, filepath.Join(dir, "wide.xlsx"))
	if err != nil {
		t.Fatal(err)
	}
	if report == nil || len(report.Losses()) != 1 || report.Losses()[0].Code != "loss.grid" {
		t.Fatalf("losses: %+v", report)
	}
	f, err := onedocument.Open(in)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if d := f.Defects(); len(d) != 1 || d[0].Code != "csv.grid-exceeded" {
		t.Fatalf("defects: %v", d)
	}
}
