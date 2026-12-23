package document_test

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/document"
)

func ExampleTable_SetColumnWidth() {
	doc := document.New()
	body, _ := doc.Body()
	table, _ := body.AddTable([][]string{{"Item", "Price"}, {"Pen", "1.50"}})
	for column, width := range []document.Twips{6000, 2000} {
		if err := table.SetColumnWidth(column, width); err != nil {
			fmt.Println(err)
		}
	}
	fmt.Println(table.Grid())
	// Output: [6000 2000]
}

func TestSetColumnWidthWithMergedCells(t *testing.T) {
	doc := document.New()
	body, err := doc.Body()
	if err != nil {
		t.Fatal(err)
	}
	table, err := body.AddTable([][]string{{"a", "b", "c"}, {"d", "e", "f"}, {"g", "h", "i"}})
	if err != nil {
		t.Fatal(err)
	}
	// Two columns merged in the first row, and two rows of the last column.
	if err := table.Merge(0, 0, 1, 2); err != nil {
		t.Fatal(err)
	}
	if err := table.Merge(1, 2, 2, 1); err != nil {
		t.Fatal(err)
	}
	if err := table.SetFormat(document.TableProperties{Width: document.Set(document.Width{Type: "dxa", Value: 9000})}); err != nil {
		t.Fatal(err)
	}
	for column, width := range []document.Twips{1000, 2000, 3000} {
		if err := table.SetColumnWidth(column, width); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if _, err := doc.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	again, err := document.OpenBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	table = firstTable(t, again)
	if got := table.Grid(); !slices.Equal(got, []document.Twips{1000, 2000, 3000}) {
		t.Errorf("grid %v", got)
	}
	var widths []string
	for row := range table.Rows() {
		for c := range row.Cells() {
			w, _ := c.Direct().Width.Get()
			widths = append(widths, fmt.Sprint(w.Value))
		}
	}
	if got, want := strings.Join(widths, " "), "3000 3000 1000 2000 3000 1000 2000 3000"; got != want {
		t.Errorf("cells %s, want %s", got, want)
	}
	if w, _ := table.Direct().Width.Get(); w.Value != 6000 {
		t.Errorf("table width %v", w)
	}
	for _, bad := range []struct {
		column int
		width  document.Twips
	}{{-1, 100}, {3, 100}, {0, 0}, {0, 1 << 20}} {
		if err := table.SetColumnWidth(bad.column, bad.width); err == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
}

func firstTable(t *testing.T, d *document.Document) document.Table {
	t.Helper()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	for b := range body.Blocks() {
		if table, ok := b.(document.Table); ok {
			return table
		}
	}
	t.Fatal("no table")
	return document.Table{}
}
