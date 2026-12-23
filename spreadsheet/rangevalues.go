package spreadsheet

import (
	"errors"
	"slices"

	"recursiveai.org/go/onedocument/calc"
)

// The most cells and nested names one reference of a chart may stand for.
const (
	maxRangeCells = 1 << 21
	maxRangeNames = 8
)

// RangeValues returns the cells a reference formula such as 'Sales'!$A$2:$A$9,
// a union (A1,B2:B4) or a defined name stands for, as they are stored: row by
// row, the areas one after another. A cell is a float64, a string, a bool, an
// error holding an error value's code, or nil when it is empty. Whole rows and
// columns end at the sheet's used range. It reports false for anything else,
// including references to other workbooks, to sheets that do not exist and to
// more than two million cells.
//
// It makes a Workbook a source for refreshing charts.
func (w *Workbook) RangeValues(formula string) ([][]any, bool) {
	root, ok := parseReference(formula)
	if !ok {
		return nil, false
	}
	budget := maxRangeCells
	return w.rangeValues(root, "", 0, &budget)
}

// parseReference parses a formula of references. A defined name may join areas
// with commas without the parentheses a formula in a cell needs.
func parseReference(formula string) (calc.Node, bool) {
	f, err := calc.Parse(formula)
	if err != nil {
		f, err = calc.Parse("(" + formula + ")")
	}
	if err != nil {
		return nil, false
	}
	return f.Root, true
}

func (w *Workbook) rangeValues(n calc.Node, sheet string, depth int, budget *int) ([][]any, bool) {
	switch n := n.(type) {
	case *calc.ParenNode:
		return w.rangeValues(n.X, sheet, depth, budget)
	case *calc.BinaryNode:
		if n.Op != calc.OpUnion || depth > 1000 {
			return nil, false
		}
		a, ok := w.rangeValues(n.X, sheet, depth+1, budget)
		if !ok {
			return nil, false
		}
		b, ok := w.rangeValues(n.Y, sheet, depth+1, budget)
		return append(a, b...), ok
	case *calc.NameNode:
		if n.Sheet.Book != "" || depth >= maxRangeNames {
			return nil, false
		}
		d, ok := w.LookupName(n.Name, n.Sheet.First)
		if !ok {
			return nil, false
		}
		root, ok := parseReference(d.Formula)
		if !ok {
			return nil, false
		}
		return w.rangeValues(root, d.Sheet, depth+1, budget)
	case *calc.RefNode:
		name := n.Sheet.First
		if name == "" {
			name = sheet
		}
		s := w.Sheet(name)
		if n.Sheet.Book != "" || n.Sheet.Last != "" && n.Sheet.Last != n.Sheet.First || s == nil || !s.ok() {
			return nil, false
		}
		return s.rangeValues(n, budget)
	}
	return nil, false
}

func (s *Sheet) rangeValues(n *calc.RefNode, budget *int) ([][]any, bool) {
	from, to := n.From, n.To
	used, _ := s.Dimension()
	switch n.Shape {
	case calc.RefCell:
		to = from
	case calc.RefRows:
		from.Column, to.Column = 1, max(1, used.To.Column)
	case calc.RefColumns:
		from.Row, to.Row = 1, max(1, used.To.Row)
	}
	r1, r2 := min(from.Row, to.Row), max(from.Row, to.Row)
	c1, c2 := min(from.Column, to.Column), max(from.Column, to.Column)
	if !(Ref{r1, c1}).Valid() || !(Ref{r2, c2}).Valid() {
		return nil, false
	}
	if rows, cols := r2-r1+1, c2-c1+1; rows > *budget/cols {
		return nil, false
	} else {
		*budget -= rows * cols
	}
	out := make([][]any, 0, r2-r1+1)
	for row := r1; row <= r2; row++ {
		cells := make([]any, c2-c1+1)
		for i := range cells {
			switch v := s.CellAt(row, c1+i).Value(); v.Type {
			case Number:
				cells[i] = v.Number
			case String:
				cells[i] = v.Text
			case Bool:
				cells[i] = v.Bool
			case Error:
				cells[i] = errors.New(v.Text)
			}
		}
		out = append(out, slices.Clip(cells))
	}
	return out, true
}
