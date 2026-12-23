package spreadsheet

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
)

// The size of a worksheet (ECMA-376 Part 1, 18.3.1.73 and 18.3.1.4, and the
// limits of Excel).
const (
	MaxRows    = calc.MaxRows
	MaxColumns = calc.MaxColumns
)

// Ref is the address of a cell. Row and Column count from 1.
type Ref struct{ Row, Column int }

// Valid reports whether r is inside a worksheet.
func (r Ref) Valid() bool {
	return r.Row >= 1 && r.Row <= MaxRows && r.Column >= 1 && r.Column <= MaxColumns
}

// String returns the address in A1 form, such as "B2", or "" for a Ref that is
// not valid.
func (r Ref) String() string {
	if !r.Valid() {
		return ""
	}
	return string(r.appendTo(nil))
}

func (r Ref) appendTo(b []byte) []byte {
	return strconv.AppendInt(appendColumn(b, r.Column), int64(r.Row), 10)
}

func appendColumn(b []byte, col int) []byte {
	var t [8]byte
	i := len(t)
	for col > 0 {
		col--
		i--
		t[i] = byte('A' + col%26)
		col /= 26
	}
	return append(b, t[i:]...)
}

// ColumnName returns the letters of column n, such as "AA" for 27, or "" when
// n is outside a worksheet.
func ColumnName(n int) string {
	if n < 1 || n > MaxColumns {
		return ""
	}
	return calc.ColumnName(n)
}

// ColumnNumber returns the number of a column given by its letters, in either
// case. It reports false for anything else.
func ColumnNumber(name string) (int, bool) {
	col, _, rest := parseAddress(name)
	return col, col > 0 && rest == "" && !strings.ContainsAny(name, "$0123456789")
}

// parseAddress reads "$A$1", "A", or "1" from the front of s. A missing column
// or row is returned as 0; a number out of range as -1.
func parseAddress[T string | []byte](s T) (col, row int, rest T) {
	i := 0
	if i < len(s) && s[i] == '$' {
		i++
	}
	for i < len(s) {
		c := s[i] | 0x20
		if c < 'a' || c > 'z' {
			break
		}
		if col >= 0 {
			col = col*26 + int(c-'a') + 1
			if col > MaxColumns {
				col = -1
			}
		}
		i++
	}
	if i < len(s) && s[i] == '$' {
		i++
	}
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		if row >= 0 {
			row = row*10 + int(s[i]-'0')
			if row > MaxRows || row == 0 {
				row = -1
			}
		}
		i++
	}
	return col, row, s[i:]
}

func badRef(s string) error {
	return diag.NewError(diag.ErrInvalid, "xlsx.invalid-reference", diag.Location{}, "not a cell reference: "+strconv.Quote(s))
}

// ParseRef reads a cell address such as "B2" or "$B$2".
func ParseRef(s string) (Ref, error) {
	col, row, rest := parseAddress(s)
	if col <= 0 || row <= 0 || rest != "" {
		return Ref{}, badRef(s)
	}
	return Ref{row, col}, nil
}

// Range is a rectangle of cells, From at its top left and To at its bottom
// right, both included.
type Range struct{ From, To Ref }

// Cells returns the range between two corners given in any order.
func Cells(a, b Ref) Range {
	return Range{Ref{min(a.Row, b.Row), min(a.Column, b.Column)}, Ref{max(a.Row, b.Row), max(a.Column, b.Column)}}
}

// ParseRange reads a reference such as "B2", "A1:C3", "B:D" or "2:5". Whole
// columns and rows become the ranges that cover them.
func ParseRange(s string) (Range, error) {
	a, b, two := strings.Cut(s, ":")
	c1, r1, rest := parseAddress(a)
	if rest != "" || c1 < 0 || r1 < 0 || (c1 == 0 && r1 == 0) {
		return Range{}, badRef(s)
	}
	c2, r2 := c1, r1
	if two {
		c2, r2, rest = parseAddress(b)
		if rest != "" || c2 < 0 || r2 < 0 || (c1 == 0) != (c2 == 0) || (r1 == 0) != (r2 == 0) {
			return Range{}, badRef(s)
		}
	} else if c1 == 0 || r1 == 0 {
		return Range{}, badRef(s)
	}
	if c1 == 0 {
		c1, c2 = 1, MaxColumns
	}
	if r1 == 0 {
		r1, r2 = 1, MaxRows
	}
	return Cells(Ref{r1, c1}, Ref{r2, c2}), nil
}

// Valid reports whether the range lies inside a worksheet with its corners in
// order.
func (g Range) Valid() bool {
	return g.From.Valid() && g.To.Valid() && g.From.Row <= g.To.Row && g.From.Column <= g.To.Column
}

// String returns the range as "A1:C3", "B:D", "2:5", or "B2" for one cell.
func (g Range) String() string {
	if !g.Valid() {
		return ""
	}
	return string(g.appendTo(nil))
}

func (g Range) appendTo(b []byte) []byte {
	whole := g.From == (Ref{1, 1}) && g.To == (Ref{MaxRows, MaxColumns})
	switch {
	case g.From == g.To || whole:
		return g.appendCells(b)
	case g.From.Row == 1 && g.To.Row == MaxRows:
		return appendColumn(append(appendColumn(b, g.From.Column), ':'), g.To.Column)
	case g.From.Column == 1 && g.To.Column == MaxColumns:
		b = append(strconv.AppendInt(b, int64(g.From.Row), 10), ':')
		return strconv.AppendInt(b, int64(g.To.Row), 10)
	}
	return g.appendCells(b)
}

// appendCells writes the range by its corners, the form files hold: "A1:A1048576"
// and not "A:A".
func (g Range) appendCells(b []byte) []byte {
	if g.From == g.To {
		return g.From.appendTo(b)
	}
	return g.To.appendTo(append(g.From.appendTo(b), ':'))
}

func (g Range) stored() string { return string(g.appendCells(nil)) }

// Contains reports whether the cell is in the range.
func (g Range) Contains(r Ref) bool {
	return r.Row >= g.From.Row && r.Row <= g.To.Row && r.Column >= g.From.Column && r.Column <= g.To.Column
}

// Overlaps reports whether the two ranges share a cell.
func (g Range) Overlaps(o Range) bool {
	return g.From.Row <= o.To.Row && o.From.Row <= g.To.Row && g.From.Column <= o.To.Column && o.From.Column <= g.To.Column
}

// parseList reads a space-separated list of references (ST_Sqref), leaving out
// what it cannot read.
func parseList(s string) []Range {
	var out []Range
	for f := range strings.FieldsSeq(s) {
		if g, err := ParseRange(f); err == nil {
			out = append(out, g)
		}
	}
	return out
}

func formatList(list []Range) string {
	var b []byte
	for i, g := range list {
		if i > 0 {
			b = append(b, ' ')
		}
		b = g.appendCells(b)
	}
	return string(b)
}
