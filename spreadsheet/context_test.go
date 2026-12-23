package spreadsheet_test

import (
	"context"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func TestReadFileContext(t *testing.T) {
	type row struct{ N int }
	file := func(n int) string {
		path := filepath.Join(t.TempDir(), "rows.xlsx")
		if err := spreadsheet.WriteFile(path, make([]row, n)); err != nil {
			t.Fatal(err)
		}
		return path
	}
	read := func(path string) func(context.Context) error {
		return func(ctx context.Context) error {
			rows, err := spreadsheet.ReadFileContext[row](ctx, path)
			if err != nil && rows != nil {
				t.Error("rows were returned with an error")
			}
			return err
		}
	}
	if err := stop.Verify(read(file(3)), read(file(2000))); err != nil {
		t.Fatal(err)
	}
}
