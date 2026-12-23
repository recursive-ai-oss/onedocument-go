package calc

import (
	"slices"
	"strings"
)

// RenameName renames a defined name. Sheet is the sheet the name belongs to,
// or "" for a name of the workbook. For a workbook name, Shadowed lists the
// sheets with a name of their own spelled the same: an unqualified use on one
// of them means that name and is left alone. Names bound by LET and LAMBDA are
// never changed.
type RenameName struct {
	Sheet, From, To string
	Shadowed        []string
}

// RenameTable renames a table.
type RenameTable struct{ From, To string }

// RenameTableColumn renames a column of a table. Inside says that the formula
// sits in the table, so that references without a table name, such as [@Qty],
// are about it.
type RenameTableColumn struct {
	Table, From, To string
	Inside          bool
}

// DeleteTableColumns removes columns of a table. Columns holds the names of
// all columns from the left as they were, Deleted those that go. A reference
// to a deleted column becomes #REF!, and a span of columns shrinks to those
// left. When every column goes, so does the table, with every reference to
// it. Inside is as for [RenameTableColumn].
type DeleteTableColumns struct {
	Table            string
	Columns, Deleted []string
	Inside           bool
}

// ConvertTable turns a table into ordinary cells: structured references to it
// become references to the cells they stand for, which name the sheet as
// Excel writes them, with absolute columns. Row is the row of the cell
// that holds the formula, for [@Column], and 0 for a formula in no cell.
// Inside is as for [RenameTableColumn].
type ConvertTable struct {
	Table  Table
	Row    int
	Inside bool
}

// MoveSheet moves a sheet to another place in tab order; Before and After are
// the sheet names in tab order before and after. It changes only a 3-D
// reference whose two ends would change places: the moved end is replaced by
// its former neighbour within the span.
type MoveSheet struct {
	Sheet         string
	Before, After []string
}

func (RenameName) edit()         {}
func (RenameTable) edit()        {}
func (RenameTableColumn) edit()  {}
func (DeleteTableColumns) edit() {}
func (ConvertTable) edit()       {}
func (MoveSheet) edit()          {}

func (e MoveSheet) adjust(s SheetSpec) SheetSpec {
	if s.Last == "" {
		return s
	}
	index := func(order []string, name string) int {
		return slices.IndexFunc(order, func(o string) bool { return strings.EqualFold(o, name) })
	}
	first, last := strings.EqualFold(s.First, e.Sheet), strings.EqualFold(s.Last, e.Sheet)
	if first == last {
		return s
	}
	i, j := index(e.Before, s.First), index(e.Before, s.Last)
	a, b := index(e.After, s.First), index(e.After, s.Last)
	if i < 0 || j < 0 || a < 0 || b < 0 || i == j || (i < j) == (a < b) {
		return s
	}
	step := 1
	if i > j {
		step = -1
	}
	if first {
		s.First = e.Before[i+step]
	} else {
		s.Last = e.Before[j-step]
	}
	if strings.EqualFold(s.First, s.Last) {
		s.Last = ""
	}
	return s
}

// renameName changes the uses of a defined name.
func (f *Formula) renameName(host string, e RenameName) *Formula {
	// Precedents knows which names are bound inside the formula.
	uses := map[Pos]bool{}
	for _, n := range f.Precedents() {
		if x, ok := n.(*NameNode); ok {
			uses[x.Pos] = true
		}
	}
	means := func(pos Pos, spec SheetSpec, name string) bool {
		if !uses[pos] || !strings.EqualFold(name, e.From) || spec.Book != "" || spec.Last != "" {
			return false
		}
		if spec.First != "" {
			return e.Sheet != "" && strings.EqualFold(spec.First, e.Sheet)
		}
		if e.Sheet != "" {
			return strings.EqualFold(host, e.Sheet)
		}
		return !slices.ContainsFunc(e.Shadowed, func(s string) bool { return strings.EqualFold(s, host) })
	}
	return f.with(func(n Node) Node {
		switch x := n.(type) {
		case *NameNode:
			if means(x.Pos, x.Sheet, x.Name) {
				c := *x
				c.Name = e.To
				return &c
			}
		case *CallNode:
			if means(x.Pos, SheetSpec{}, x.Name) {
				c := *x
				c.Name = e.To
				return &c
			}
		}
		return n
	})
}

// adjustTable applies an edit of a table to the formula.
func (f *Formula) adjustTable(host string, e Edit) *Formula {
	return f.with(func(n Node) Node {
		switch e := e.(type) {
		case RenameTable:
			switch x := n.(type) {
			case *TableNode:
				if x.Sheet.Book == "" && strings.EqualFold(x.Table, e.From) {
					c := *x
					c.Table = e.To
					return &c
				}
			case *NameNode:
				if x.Sheet.IsZero() && strings.EqualFold(x.Name, e.From) {
					c := *x
					c.Name = e.To
					return &c
				}
			}
		case RenameTableColumn:
			x, ok := n.(*TableNode)
			if !ok || !tableIs(x, e.Table, e.Inside) {
				return n
			}
			c := *x
			if strings.EqualFold(c.First, e.From) {
				c.First = e.To
			}
			if strings.EqualFold(c.Last, e.From) {
				c.Last = e.To
			}
			if c != *x {
				return &c
			}
		case DeleteTableColumns:
			return deleteColumns(n, e)
		case ConvertTable:
			switch x := n.(type) {
			case *TableNode:
				if tableIs(x, e.Table.Name, e.Inside) {
					return convertRef(x, host, e)
				}
			case *NameNode:
				if x.Sheet.IsZero() && strings.EqualFold(x.Name, e.Table.Name) {
					return convertRef(&TableNode{Pos: x.Pos, Table: x.Name}, host, e)
				}
			}
		}
		return n
	})
}

func tableIs(x *TableNode, name string, inside bool) bool {
	return x.Sheet.Book == "" && (strings.EqualFold(x.Table, name) || inside && x.Table == "")
}

func columnIndex(columns []string, name string) int {
	return slices.IndexFunc(columns, func(s string) bool { return strings.EqualFold(s, name) })
}

func deleteColumns(n Node, e DeleteTableColumns) Node {
	gone := func(name string) bool { return columnIndex(e.Deleted, name) >= 0 }
	all := !slices.ContainsFunc(e.Columns, func(s string) bool { return !gone(s) })
	switch x := n.(type) {
	case *NameNode:
		if all && x.Sheet.IsZero() && strings.EqualFold(x.Name, e.Table) {
			return refError(x.Pos)
		}
	case *TableNode:
		if !tableIs(x, e.Table, e.Inside) {
			return n
		}
		if all {
			return refError(x.Pos)
		}
		if x.First == "" {
			return n
		}
		if x.Last == "" {
			if gone(x.First) {
				return refError(x.Pos)
			}
			return n
		}
		i, j := columnIndex(e.Columns, x.First), columnIndex(e.Columns, x.Last)
		if i < 0 || j < 0 {
			return n
		}
		i, j = min(i, j), max(i, j)
		for i <= j && gone(e.Columns[i]) {
			i++
		}
		for j >= i && gone(e.Columns[j]) {
			j--
		}
		if i > j {
			return refError(x.Pos)
		}
		c := *x
		c.First, c.Last = e.Columns[i], e.Columns[j]
		if i == j {
			c.Last = ""
		}
		if c != *x {
			return &c
		}
	}
	return n
}

// convertRef writes a structured reference as the cells it stands for.
func convertRef(x *TableNode, host string, e ConvertTable) Node {
	t := e.Table
	a := t.Range
	first, last := a.Row1+t.HeaderRows, a.Row2-t.TotalsRows
	rel := false
	switch {
	case x.Items&TableThisRow != 0:
		if e.Row < first || e.Row > last {
			return refError(x.Pos)
		}
		first, last, rel = e.Row, e.Row, true
	case x.Items&TableAll != 0:
		first, last = a.Row1, a.Row2
	case x.Items != 0:
		from, to := 0, 0
		add := func(on bool, r1, r2 int) {
			if on && r1 <= r2 {
				if from == 0 || r1 < from {
					from = r1
				}
				to = max(to, r2)
			}
		}
		add(x.Items&TableHeaders != 0 && t.HeaderRows > 0, a.Row1, a.Row1)
		add(x.Items&TableData != 0, first, last)
		add(x.Items&TableTotals != 0 && t.TotalsRows > 0, a.Row2, a.Row2)
		if from == 0 {
			return refError(x.Pos)
		}
		first, last = from, to
	}
	left, right := a.Column1, a.Column2
	if x.First != "" {
		i := columnIndex(t.Columns, x.First)
		j := i
		if x.Last != "" {
			j = columnIndex(t.Columns, x.Last)
		}
		if i < 0 || j < 0 {
			return refError(x.Pos)
		}
		left, right = a.Column1+min(i, j), a.Column1+max(i, j)
	}
	out := &RefNode{Pos: x.Pos, Shape: RefArea,
		From: CellRef{Row: first, Column: left, AbsRow: !rel, AbsColumn: true},
		To:   CellRef{Row: last, Column: right, AbsRow: !rel, AbsColumn: true}}
	if first == last && left == right {
		out.Shape = RefCell
	}
	// Excel names the sheet even where the formula stands on it.
	out.Sheet.First = a.Sheet
	return out
}

// Moved returns the formula as it reads after its own cell has been cut and
// pasted by e, as opposed to [Formula.Adjust], which is for a formula that
// stays. It keeps referring to the same cells: a reference into the block
// follows it, one into cells that are overwritten becomes #REF!, and on a
// move to another sheet a reference to the sheet left behind names it.
func (f *Formula) Moved(e MoveCells) (moved *Formula, changed bool) {
	dest := e.ToSheet
	if dest == "" {
		dest = e.From.Sheet
	}
	if strings.EqualFold(dest, e.From.Sheet) {
		return f.Adjust(e.From.Sheet, e)
	}
	out := f.with(func(n Node) Node {
		x, ok := n.(*RefNode)
		if !ok || x.Sheet.Book != "" || x.Sheet.Last != "" {
			return n
		}
		if x.Sheet.First != "" {
			return moveRef(x, x.Sheet.First, dest, e)
		}
		// An unqualified reference meant the sheet left behind. One that
		// follows the block stays unqualified on the new sheet.
		local := e
		local.ToSheet = ""
		to := x.To
		if x.Shape == RefCell {
			to = x.From
		}
		if x.Shape != RefRows && x.Shape != RefColumns &&
			e.From.Contains(x.From.Row, x.From.Column) && e.From.Contains(to.Row, to.Column) {
			return moveRef(x, e.From.Sheet, e.From.Sheet, local)
		}
		c := *x
		c.Sheet.First = e.From.Sheet
		return &c
	})
	return out, out != f
}
