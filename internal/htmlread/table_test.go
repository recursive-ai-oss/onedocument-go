package htmlread

import (
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/internal/flow"
)

// places is the rows times the columns of the tables of a page, and the text in
// their cells.
func places(t *testing.T, page string) (grid, texts int) {
	t.Helper()
	res, err := Read([]byte(page), Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range res.Document.Blocks {
		if b.Kind != flow.Table {
			continue
		}
		columns := len(b.Table.Widths)
		for _, row := range b.Table.Rows {
			for _, c := range row.Cells {
				columns = max(columns, c.Column+c.ColSpan)
				texts += len(c.Blocks)
			}
		}
		grid += columns * len(b.Table.Rows)
	}
	return grid, texts
}

func TestSpansCannotClaimAHugeTable(t *testing.T) {
	rows := func(n int, cells string) string { return strings.Repeat("<tr>"+cells+"</tr>", n) }
	for name, page := range map[string]string{
		"both spans": rows(1500, "<td colspan=1000 rowspan=65534>a</td>"),
		"wide":       rows(1500, "<td colspan=1000>a</td>"),
		"col":        "<col span=1000>" + rows(1500, "<td>a</td>"),
		"late":       rows(1500, "<td>a</td>") + rows(1, strings.Repeat("<td>a</td>", 1000)),
		"tables":     strings.Repeat("<table>"+rows(200, "<td colspan=1000>a</td>")+"</table>", 20),
	} {
		if !strings.HasPrefix(page, "<table>") {
			page = "<table>" + page + "</table>"
		}
		if grid, _ := places(t, page); grid > maxGrid {
			t.Errorf("%s: %d places, more than %d", name, grid, maxGrid)
		}
	}
}

// A heading over a long table, spanning "everything", costs no row of it.
func TestWideHeadingKeepsTheRows(t *testing.T) {
	page := "<table><tr><th colspan=1000>h</th></tr>" +
		strings.Repeat("<tr><td>a</td><td>b</td></tr>", 5000) + "</table>"
	if grid, texts := places(t, page); texts != 10001 || grid > maxGrid {
		t.Errorf("%d places and %d texts", grid, texts)
	}
}
