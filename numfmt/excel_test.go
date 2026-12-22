package numfmt

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

func readTSV(t testing.TB, name string, columns int) [][]string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]string
	for i, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if i == 0 {
			continue
		}
		row := strings.Split(line, "\t")
		for i := range row {
			row[i] = strings.ReplaceAll(row[i], `\\`, `\`)
		}
		if len(row) != columns {
			t.Fatalf("%s line %d: %d columns", name, i+1, len(row))
		}
		rows = append(rows, row)
	}
	return rows
}

// TestExcelGrid replays the answers recorded from Excel. The expected string
// is what TEXT returned, which unlike a cell does not depend on the width of a
// column; for text values it is the cell, since TEXT turns "12" into a number.
func TestExcelGrid(t *testing.T) {
	rows := readTSV(t, "excel-grid.tsv", 6)
	if len(rows) != 7602 {
		t.Fatalf("%d rows", len(rows))
	}
	misses := 0
	miss := func(row []string, got string) {
		if misses++; misses <= 60 {
			t.Errorf("%s: code %q value %q: got %q, TEXT %q, cell %q", row[0], row[1], row[3], got, row[4], row[5])
		}
	}
	for _, row := range rows {
		code, kind, value, text, cell := row[1], row[2], row[3], row[4], row[5]
		f, err := Parse(code)
		if cell == "<none>" {
			if err == nil {
				miss(row, "no parse error")
			}
			continue
		}
		if err != nil {
			miss(row, err.Error())
			continue
		}
		if kind == "t" {
			want := cell
			if strings.Contains(code, "*") {
				want = text
			}
			if got, res := f.FormatText(value, Options{}); got != want || res.Status != OK {
				miss(row, got)
			}
			continue
		}
		v, err := strconv.ParseFloat(value, 64)
		if err != nil {
			t.Fatal(err)
		}
		got, res := f.FormatNumber(v, Options{})
		if text == "#VALUE!" {
			// Either the value cannot be shown, or it is longer than
			// TEXT may return.
			if res.Status == OK && len(got) <= 255 || strings.Trim(cell, "#") != "" {
				miss(row, got)
			}
			continue
		}
		if got != text || res.Status != OK {
			miss(row, got)
		}
	}
	t.Logf("%d of %d recorded answers reproduced", len(rows)-misses, len(rows))
}

func TestExcelLocales(t *testing.T) {
	rows := readTSV(t, "excel-locales.tsv", 3)
	misses := 0
	for _, row := range rows {
		v, err := strconv.ParseFloat(row[1], 64)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := MustParse(row[0]).FormatNumber(v, Options{}); got != row[2] {
			if misses++; misses <= 40 {
				t.Errorf("code %q value %s: got %q, want %q", row[0], row[1], got, row[2])
			}
		}
	}
	t.Logf("%d of %d recorded answers reproduced", len(rows)-misses, len(rows))
}
