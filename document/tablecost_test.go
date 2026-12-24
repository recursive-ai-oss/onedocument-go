package document

import "testing"

// The cells that a vertical merge covers are noted once, where the merge
// begins, so none of them loses what its own row says of it.
func TestCoveredCellsKeepTheirPlace(t *testing.T) {
	d := New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	table, err := body.AddTable([][]string{{"a", "b"}, {"", "c"}, {"", "d"}, {"", "e"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := table.Merge(0, 0, 4, 1); err != nil {
		t.Fatal(err)
	}
	info := table.info()
	for r, row := range table.rowNodes() {
		for i, n := range cellNodes(row) {
			if p := info.cells[n]; len(p.conditions) == 0 || p.first != (i == 0) {
				t.Errorf("row %d, cell %d: %+v", r, i, p)
			}
		}
	}
}
