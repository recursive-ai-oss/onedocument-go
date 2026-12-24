package htmldoc_test

import (
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/html/htmldoc"
)

// Short rows of a wide table are not filled out with empty cells.
func TestShortRowsOfAWideTable(t *testing.T) {
	page := "<table><tr>" + strings.Repeat("<td>a</td>", 500) + "</tr>" +
		strings.Repeat("<tr><td>b</td></tr>", 100) + "</table>"
	file, err := htmldoc.ParseString(page)
	if err != nil {
		t.Fatal(err)
	}
	body, err := file.Document.Body()
	if err != nil {
		t.Fatal(err)
	}
	cells := 0
	for table := range body.Tables() {
		for row := range table.Rows() {
			for range row.Cells() {
				cells++
			}
		}
		if grid := table.Logical(); grid.Columns != 500 || grid.Rows() != 101 {
			t.Errorf("%d columns, %d rows", grid.Columns, grid.Rows())
		}
	}
	if cells != 600 {
		t.Errorf("%d cells", cells)
	}
}
