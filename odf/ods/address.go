package ods

import (
	"strings"

	"recursiveai.org/go/onedocument/spreadsheet"
)

// A cell range address (OpenDocument 1.3 Part 3, 18.3.1) is a sheet name, a
// '.', and a cell, twice with a ':' between for a range; '$' marks what is
// absolute and apostrophes quote a sheet name.

type address struct {
	sheet     string
	from, to  spreadsheet.Ref
	single    bool
	abs       [4]bool // row and column of from, then of to
	wholeRows bool
	wholeCols bool
	valid     bool
}

// splitAddresses splits a list of addresses, which spaces separate.
func splitAddresses(s string) []string {
	var out []string
	start, quoted := 0, false
	for i := 0; i <= len(s); i++ {
		switch {
		case i < len(s) && s[i] == '\'':
			quoted = !quoted
		case i == len(s) || s[i] == ' ' && !quoted:
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	return out
}

// cutSheet takes the sheet name and its '.' from the front of an address.
func cutSheet(s string) (sheet, rest string, ok bool) {
	s = strings.TrimPrefix(s, "$")
	if strings.HasPrefix(s, "'") {
		for i := 1; i < len(s); i++ {
			if s[i] != '\'' {
				continue
			}
			if i+1 < len(s) && s[i+1] == '\'' {
				i++
				continue
			}
			rest, ok = strings.CutPrefix(s[i+1:], ".")
			return strings.ReplaceAll(s[1:i], "''", "'"), rest, ok
		}
		return "", "", false
	}
	return strings.Cut(s, ".")
}

// cutCell reads one end: a cell, a column or a row.
func cutCell(s string) (ref spreadsheet.Ref, absRow, absCol bool, ok bool) {
	i := 0
	if i < len(s) && s[i] == '$' {
		absCol, i = true, i+1
	}
	start := i
	for i < len(s) && s[i] >= 'A' && s[i] <= 'Z' && i-start < 4 {
		ref.Column = ref.Column*26 + int(s[i]-'A') + 1
		i++
	}
	if i == start && absCol {
		absCol, absRow = false, true
	} else if i < len(s) && s[i] == '$' {
		absRow, i = true, i+1
	}
	start = i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' && i-start < 8 {
		ref.Row = ref.Row*10 + int(s[i]-'0')
		i++
	}
	ok = i == len(s) && i > 0 && ref.Column <= spreadsheet.MaxColumns && ref.Row <= spreadsheet.MaxRows &&
		(ref.Column > 0 || ref.Row > 0)
	return ref, absRow, absCol, ok
}

func parseAddress(s string) address {
	var a address
	sheet, rest, ok := cutSheet(s)
	if !ok {
		return a
	}
	a.sheet = sheet
	first, second, ranged := strings.Cut(rest, ":")
	var r, c bool
	if a.from, r, c, ok = cutCell(first); !ok {
		return a
	}
	a.abs[0], a.abs[1] = r, c
	a.to, a.abs[2], a.abs[3], a.single = a.from, r, c, !ranged
	if ranged {
		if strings.Contains(second, ".") {
			other, rest, ok := cutSheet(second)
			if !ok || other != "" && other != sheet {
				return a
			}
			second = rest
		}
		if a.to, r, c, ok = cutCell(second); !ok {
			return a
		}
		a.abs[2], a.abs[3] = r, c
	}
	a.wholeCols = a.from.Row == 0 && a.to.Row == 0
	a.wholeRows = a.from.Column == 0 && a.to.Column == 0
	a.valid = a.wholeCols || a.wholeRows || a.from.Valid() && a.to.Valid()
	return a
}

// cells returns the range an address covers.
func (a address) cells() spreadsheet.Range {
	from, to := a.from, a.to
	if a.wholeCols {
		from.Row, to.Row = 1, spreadsheet.MaxRows
	}
	if a.wholeRows {
		from.Column, to.Column = 1, spreadsheet.MaxColumns
	}
	return spreadsheet.Cells(from, to)
}

// quoteSheet writes a sheet name for a formula of Excel.
func quoteSheet(name string) string {
	plain := name != ""
	for i, r := range name {
		plain = plain && (r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && (r >= '0' && r <= '9' || r == '.') || r > 127)
	}
	if plain {
		if _, _, _, ok := cutCell(strings.ToUpper(name)); !ok {
			return name
		}
	}
	return "'" + strings.ReplaceAll(name, "'", "''") + "'"
}

// formula writes the address as Excel writes it in a formula, keeping what is
// absolute.
func (a address) formula(sheet string) string {
	end := func(ref spreadsheet.Ref, absRow, absCol bool) string {
		var b strings.Builder
		if ref.Column > 0 {
			if absCol {
				b.WriteByte('$')
			}
			b.WriteString(spreadsheet.ColumnName(ref.Column))
		}
		if ref.Row > 0 {
			if absRow {
				b.WriteByte('$')
			}
			b.WriteString(itoa(ref.Row))
		}
		return b.String()
	}
	out := quoteSheet(sheet) + "!" + end(a.from, a.abs[0], a.abs[1])
	if !a.single || a.wholeCols || a.wholeRows {
		out += ":" + end(a.to, a.abs[2], a.abs[3])
	}
	return out
}

// odfAddress writes a range as a cell range address. absolute puts '$' before
// every part.
func odfAddress(sheet string, g spreadsheet.Range, absolute bool) string {
	name := quoteSheet(sheet)
	d := ""
	if absolute {
		d = "$"
	}
	end := func(r spreadsheet.Ref) string {
		return d + name + "." + d + spreadsheet.ColumnName(r.Column) + d + itoa(r.Row)
	}
	out := end(g.From)
	if g.To != g.From {
		out += ":" + end(g.To)
	}
	return out
}
