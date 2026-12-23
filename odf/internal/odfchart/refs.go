package odfchart

import (
	"strconv"
	"strings"
	"unicode"

	"recursiveai.org/go/onedocument/drawing"
)

const (
	maxRow    = 1 << 20
	maxColumn = 1 << 14
)

func accentColor(i int) drawing.Color {
	c := drawing.ThemeColorRef("accent" + strconv.Itoa(i%6+1))
	// The colours of a seventh series on are darker and lighter turns of the
	// first six.
	switch i / 6 % 3 {
	case 1:
		c = c.With(drawing.OpLumMod, 60000)
	case 2:
		c = c.With(drawing.OpLumMod, 80000).With(drawing.OpLumOff, 20000)
	}
	return c
}

func columnName(n int) string {
	var b []byte
	for ; n > 0; n = (n - 1) / 26 {
		b = append([]byte{byte('A' + (n-1)%26)}, b...)
	}
	return string(b)
}

// area is a range of cells of one table; rows and columns count from 1.
type area struct {
	table                      string
	col, row, lastCol, lastRow int
}

func cellOf(s string) (col, row int, ok bool) {
	s = strings.TrimPrefix(s, "$")
	i := 0
	for i < len(s) && (s[i] >= 'A' && s[i] <= 'Z' || s[i] >= 'a' && s[i] <= 'z') {
		col = col*26 + int(s[i]|0x20-'a') + 1
		if col > maxColumn {
			return 0, 0, false
		}
		i++
	}
	if i == 0 {
		return 0, 0, false
	}
	row, err := strconv.Atoi(strings.TrimPrefix(s[i:], "$"))
	return col, row, err == nil && row > 0 && row <= maxRow
}

// splitSheet takes a quoted or plain table name and the separator sep off the
// front of s. Without a separator the name is empty.
func splitSheet(s string, sep byte) (name, rest string, ok bool) {
	s = strings.TrimPrefix(s, "$")
	if strings.HasPrefix(s, "'") {
		var b strings.Builder
		for i := 1; i < len(s); i++ {
			if s[i] != '\'' {
				b.WriteByte(s[i])
				continue
			}
			if i+1 < len(s) && s[i+1] == '\'' {
				b.WriteByte('\'')
				i++
				continue
			}
			if i+1 < len(s) && s[i+1] == sep {
				return b.String(), s[i+2:], true
			}
			return "", "", false
		}
		return "", "", false
	}
	if i := strings.LastIndexByte(s, sep); i >= 0 {
		return s[:i], s[i+1:], true
	}
	return "", s, true
}

func quoteSheet(s string) string {
	plain := s != ""
	for i, r := range s {
		if !(unicode.IsLetter(r) || r == '_' || i > 0 && (unicode.IsDigit(r) || r == '-')) {
			plain = false
		}
	}
	if plain {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// formulaSheet writes a sheet name as a formula does. A name that a formula
// would read as something else, one with a hyphen among them, is quoted
// (ECMA-376 Part 1, 18.17.2.3).
func formulaSheet(s string) string {
	plain := s != "" && !strings.EqualFold(s, "TRUE") && !strings.EqualFold(s, "FALSE") && !looksR1C1(s)
	for i, r := range s {
		if !(unicode.IsLetter(r) || r == '_' || i > 0 && (unicode.IsDigit(r) || r == '.')) {
			plain = false
		}
	}
	if _, _, isCell := cellOf(s); plain && !isCell {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// looksR1C1 reports whether s reads as a row, a column or a cell written R1C1.
func looksR1C1(s string) bool {
	digits := func(t string) string { return strings.TrimLeft(t, "0123456789") }
	rest := strings.ToUpper(s)
	if strings.HasPrefix(rest, "R") {
		rest = digits(rest[1:])
	}
	if strings.HasPrefix(rest, "C") {
		rest = digits(rest[1:])
	}
	return rest == ""
}

// parseRange reads two cells, the second of which may name the table again.
func parseRange(table, s string, sep byte) (area, bool) {
	first, second, two := strings.Cut(s, ":")
	a := area{table: table}
	var ok bool
	if a.col, a.row, ok = cellOf(first); !ok {
		return area{}, false
	}
	a.lastCol, a.lastRow = a.col, a.row
	if two {
		if sep == '.' {
			var name string
			if name, second, ok = splitSheet(second, sep); !ok || name != "" && name != table {
				return area{}, false
			}
		}
		if a.lastCol, a.lastRow, ok = cellOf(second); !ok || a.lastCol < a.col || a.lastRow < a.row {
			return area{}, false
		}
	}
	return a, true
}

// addressOf turns a reference such as Sheet1!$B$2:$B$5 into a cell range
// address (OpenDocument 1.3 Part 3, 18.3.6).
func addressOf(ref string) (string, bool) {
	name, rest, ok := splitSheet(strings.TrimPrefix(ref, "="), '!')
	if !ok || name == "" || strings.ContainsAny(name, "[]") {
		return "", false
	}
	a, ok := parseRange(name, rest, '!')
	if !ok {
		return "", false
	}
	cell := func(col, row int) string {
		return quoteSheet(a.table) + ".$" + columnName(col) + "$" + strconv.Itoa(row)
	}
	out := cell(a.col, a.row)
	if a.lastCol != a.col || a.lastRow != a.row {
		out += ":" + cell(a.lastCol, a.lastRow)
	}
	return out, true
}

// parseAddress reads one cell range address.
func parseAddress(s string) (area, bool) {
	name, rest, ok := splitSheet(s, '.')
	if !ok {
		return area{}, false
	}
	// A name before the colon is found by the last dot, which may be the one
	// after it.
	if first, second, two := strings.Cut(rest, ":"); two {
		return parseRange(name, first+":"+second, '.')
	}
	if i := strings.IndexByte(name, ':'); i >= 0 && !strings.HasPrefix(s, "'") && !strings.HasPrefix(s, "$'") {
		table, first, ok := splitSheet(name[:i], '.')
		if !ok {
			return area{}, false
		}
		second := rest
		a, ok := parseRange(table, first+":."+second, '.')
		return a, ok
	}
	return parseRange(name, rest, '.')
}

// addresses splits a list of cell range addresses at the spaces outside quotes.
func addresses(s string) []string {
	var out []string
	quoted, start := false, 0
	for i := 0; i <= len(s); i++ {
		switch {
		case i == len(s) || s[i] == ' ' && !quoted:
			if i > start && len(out) < 256 {
				out = append(out, s[start:i])
			}
			start = i + 1
		case s[i] == '\'':
			quoted = !quoted
		}
	}
	return out
}

// formulaOf writes an area as a reference of SpreadsheetML.
func (a area) formula(sheet string) string {
	out := formulaSheet(sheet) + "!$" + columnName(a.col) + "$" + strconv.Itoa(a.row)
	if a.lastCol != a.col || a.lastRow != a.row {
		out += ":$" + columnName(a.lastCol) + "$" + strconv.Itoa(a.lastRow)
	}
	return out
}
