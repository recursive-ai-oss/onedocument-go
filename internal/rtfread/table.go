package rtfread

import (
	"slices"
	"strings"
)

// GridCell is a cell of a table laid on the grid of all its cell edges.
type GridCell struct {
	Column, Span int
	RowSpan      int
	// VFirst starts a vertical merge and VContinue continues one.
	VFirst, VContinue bool
	Def               CellDef
	Blocks            []Block
}

// Layout is a table on its grid.
type Layout struct {
	// Left is the position of the first grid line and Widths the columns, in
	// twips.
	Left   int
	Widths []int
	Rows   [][]GridCell
	// Before and After count the grid columns a row leaves empty at its
	// sides.
	Before, After []int
}

// defaultCellWidth is that of a cell whose row gives no edge for it.
const defaultCellWidth = 1440

// maxGridColumns bounds the columns of one table: rows whose edges all differ
// would otherwise make a grid as large as their product.
const maxGridColumns = 4096

// edges returns the left edge of a row and the right edge of each of its
// cells, increasing.
func edges(r *Row) (int, []int) {
	left := r.Def.Left
	out := make([]int, len(r.Cells))
	at := left
	for i := range r.Cells {
		right := at + defaultCellWidth
		if i < len(r.Def.Cells) && r.Def.Cells[i].Right > at {
			right = r.Def.Cells[i].Right
		} else if i < len(r.Def.Cells) {
			right = at + 1
		}
		out[i], at = right, right
	}
	return left, out
}

// Grid lays a table's cells on the grid made of every cell edge of every row,
// merging the cells marked as merged.
func Grid(t *Table) Layout {
	var all []int
	for i := range t.Rows {
		left, e := edges(&t.Rows[i])
		all = append(append(all, left), e...)
	}
	slices.Sort(all)
	all = slices.Compact(all)
	if len(all) > maxGridColumns+1 {
		all = all[:maxGridColumns+1]
	}
	var l Layout
	if len(all) == 0 {
		return l
	}
	l.Left = all[0]
	for i := 1; i < len(all); i++ {
		l.Widths = append(l.Widths, all[i]-all[i-1])
	}
	index := func(edge int) int {
		i, _ := slices.BinarySearch(all, edge)
		return min(i, len(all)-1)
	}
	above := map[int][2]int{} // by column: the first cell of the open merge
	for i := range t.Rows {
		row := &t.Rows[i]
		left, e := edges(row)
		before := index(left)
		at := before
		var cells []GridCell
		for j := range row.Cells {
			var def CellDef
			if j < len(row.Def.Cells) {
				def = row.Def.Cells[j]
			}
			end := max(index(e[j]), at)
			if def.Merge && len(cells) > 0 {
				c := &cells[len(cells)-1]
				c.Span += end - at
				if hasContent(row.Cells[j]) {
					c.Blocks = append(c.Blocks, row.Cells[j]...)
				}
				at = end
				continue
			}
			cells = append(cells, GridCell{Column: at, Span: max(end-at, 1), RowSpan: 1, VFirst: def.VFirst,
				VContinue: def.VMerge, Def: def, Blocks: row.Cells[j]})
			at = max(end, at+1)
		}
		for j := range cells {
			c := &cells[j]
			if c.VContinue {
				if first, ok := above[c.Column]; ok {
					l.Rows[first[0]][first[1]].RowSpan++
					continue
				}
				c.VContinue, c.VFirst = false, true
			}
			if c.VFirst {
				above[c.Column] = [2]int{i, j}
			} else {
				delete(above, c.Column)
			}
		}
		l.Rows = append(l.Rows, cells)
		l.Before = append(l.Before, before)
		l.After = append(l.After, max(len(l.Widths)-at, 0))
	}
	return l
}

func hasContent(blocks []Block) bool {
	for _, b := range blocks {
		if b.Table != nil || len(b.Para.Inlines) > 0 {
			return true
		}
	}
	return false
}

// Hyperlink splits the instruction of a HYPERLINK field into the address and
// the place in it (ECMA-376 Part 1, 17.16.5.25). ok is false for another
// field.
func Hyperlink(instr string) (target, anchor string, ok bool) {
	var words []string
	s := strings.TrimSpace(instr)
	for s != "" && len(words) < 16 {
		var w string
		if s[0] == '"' {
			end := strings.IndexByte(s[1:], '"')
			if end < 0 {
				w, s = s[1:], ""
			} else {
				w, s = s[1:end+1], s[end+2:]
			}
			// A quoted argument is never a switch.
			w = "\x00" + w
		} else if i := strings.IndexAny(s, " \t\""); i >= 0 {
			w, s = s[:i], s[i:]
		} else {
			w, s = s, ""
		}
		words = append(words, w)
		s = strings.TrimLeft(s, " \t")
	}
	if len(words) == 0 || !strings.EqualFold(words[0], "HYPERLINK") {
		return "", "", false
	}
	for i := 1; i < len(words); i++ {
		switch w := words[i]; {
		case strings.EqualFold(w, `\l`) && i+1 < len(words):
			i++
			anchor = strings.TrimPrefix(words[i], "\x00")
		case (w == `\o` || w == `\t` || w == `\m`) && i+1 < len(words):
			i++
		case strings.HasPrefix(w, `\`):
		default:
			target = strings.TrimPrefix(w, "\x00")
		}
	}
	return target, anchor, target != "" || anchor != ""
}
