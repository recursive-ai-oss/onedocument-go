package spreadsheet

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"recursiveai.org/go/onedocument/diag"
)

// stored returns the cells of g that hold something, content or format, in row
// order. The sheet must be loaded.
func (s *Sheet) stored(g Range) []Cell {
	rows := s.data.rows
	first, _ := slices.BinarySearchFunc(rows, g.From.Row, func(r row, n int) int { return cmp.Compare(int(r.num), n) })
	var out []Cell
	for i := first; i < len(rows) && int(rows[i].num) <= g.To.Row; i++ {
		for _, c := range rows[i].cells {
			if int(c.col) >= g.From.Column && int(c.col) <= g.To.Column {
				out = append(out, Cell{s: s, ref: Ref{int(rows[i].num), int(c.col)}})
			}
		}
	}
	return out
}

// splitsArray reports whether g holds some but not all cells of an array
// formula, which cannot be changed in part.
func (s *Sheet) splitsArray(g Range) bool {
	return slices.ContainsFunc(s.data.arrays, func(a Range) bool {
		return a.Overlaps(g) && !(g.Contains(a.From) && g.Contains(a.To))
	})
}

// ClearRange removes the content and the formats of the cells of g, and the
// merged ranges that lie inside it. Comments, links, rules and tables stay. A
// range that holds part of an array formula is refused.
func (s *Sheet) ClearRange(g Range) error {
	if err := s.Load(); err != nil {
		return err
	}
	if !g.Valid() {
		return invalid("xlsx.invalid-range", "not a range")
	}
	if s.splitsArray(g) {
		return invalid("xlsx.array-formula", "part of an array formula cannot be cleared")
	}
	for _, m := range s.MergedCells() {
		if g.Contains(m.From) && g.Contains(m.To) {
			s.Unmerge(m)
		}
	}
	for _, c := range s.stored(g) {
		// The format goes first, so that a cell left with nothing is removed.
		if err := c.SetStyleIndex(0); err != nil {
			return err
		}
		if err := c.Clear(); err != nil {
			return err
		}
	}
	return nil
}

// RestyleRange changes the look of every cell of g, empty ones included:
// change is given each cell's style to alter, and is called once for each
// format the cells have, not once for each cell. A range of more cells than
// [diag.Limits.MaxCells] is refused; to format whole rows or columns use
// [Sheet.Row] and [Sheet.Column].
//
//	err := sheet.RestyleRange(g, func(st *spreadsheet.Style) { st.Font.Bold = true })
func (s *Sheet) RestyleRange(g Range, change func(*Style)) error {
	if err := s.Load(); err != nil {
		return err
	}
	if !g.Valid() {
		return invalid("xlsx.invalid-range", "not a range")
	}
	if n := int64(g.To.Row-g.From.Row+1) * int64(g.To.Column-g.From.Column+1); n > int64(s.wb.lim.MaxCells) {
		return &diag.LimitError{Limit: "MaxCells", Max: int64(s.wb.lim.MaxCells), Location: diag.Location{Sheet: s.name}}
	}
	styles := s.wb.Styles()
	changed := map[int]int{}
	for row := g.From.Row; row <= g.To.Row; row++ {
		for col := g.From.Column; col <= g.To.Column; col++ {
			c := Cell{s: s, ref: Ref{row, col}}
			old := c.StyleIndex()
			to, ok := changed[old]
			if !ok {
				st := c.Style()
				change(&st)
				var err error
				if to, err = styles.Add(st); err != nil {
					return err
				}
				changed[old] = to
			}
			if err := c.SetStyleIndex(to); err != nil {
				return err
			}
		}
	}
	return nil
}

// SetValues writes a block of values with its top left corner at at, one inner
// slice for each row. A value is a string, a bool, a number of any of Go's
// integer and floating-point types, a [time.Time] (stored as a date) or nil,
// which empties the cell. Cells keep their formats, except that a date gives a
// cell that does not show one a date format. Nothing is written when a value
// has another type or the block does not fit on the sheet.
func (s *Sheet) SetValues(at Ref, values [][]any) error {
	if err := s.Load(); err != nil {
		return err
	}
	if !at.Valid() || len(values) > MaxRows-at.Row+1 {
		return invalid("xlsx.invalid-range", "the values do not fit on the sheet")
	}
	for _, row := range values {
		if len(row) > MaxColumns-at.Column+1 {
			return invalid("xlsx.invalid-range", "the values do not fit on the sheet")
		}
		for _, v := range row {
			switch v.(type) {
			case nil, string, bool, time.Time, float32, float64,
				int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
			default:
				return invalid("xlsx.value-type", "a value has a type a cell cannot hold")
			}
		}
	}
	for i, row := range values {
		for j, v := range row {
			if err := (Cell{s: s, ref: Ref{at.Row + i, at.Column + j}}).set(v); err != nil {
				return err
			}
		}
	}
	return nil
}

// set writes one of the values [Sheet.SetValues] takes.
func (c Cell) set(v any) error {
	switch v := v.(type) {
	case string:
		return c.SetString(v)
	case bool:
		return c.SetBool(v)
	case time.Time:
		return c.SetDate(v)
	case float64:
		return c.SetNumber(v)
	case float32:
		// The number as written, not its nearest double.
		f, _ := strconv.ParseFloat(strconv.FormatFloat(float64(v), 'g', -1, 32), 64)
		return c.SetNumber(f)
	case int:
		return c.SetNumber(float64(v))
	case int8:
		return c.SetNumber(float64(v))
	case int16:
		return c.SetNumber(float64(v))
	case int32:
		return c.SetNumber(float64(v))
	case int64:
		return c.SetNumber(float64(v))
	case uint:
		return c.SetNumber(float64(v))
	case uint8:
		return c.SetNumber(float64(v))
	case uint16:
		return c.SetNumber(float64(v))
	case uint32:
		return c.SetNumber(float64(v))
	case uint64:
		return c.SetNumber(float64(v))
	}
	if !c.Exists() {
		return nil
	}
	style := c.StyleIndex()
	if err := c.Clear(); err != nil {
		return err
	}
	if c.StyleIndex() == style {
		return nil
	}
	return c.SetStyleIndex(style)
}
