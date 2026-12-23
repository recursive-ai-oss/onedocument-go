package calc

import (
	"slices"
	"strings"
)

// rewrite returns n with every node replaced by what f gives for it, bottom
// up. Nodes that don't change, and subtrees without changes, are shared.
func rewrite(n Node, f func(Node) Node) Node {
	switch x := n.(type) {
	case *UnaryNode:
		if y := rewrite(x.X, f); y != x.X {
			c := *x
			c.X = y
			n = &c
		}
	case *BinaryNode:
		a, b := rewrite(x.X, f), rewrite(x.Y, f)
		if a != x.X || b != x.Y {
			c := *x
			c.X, c.Y = a, b
			n = &c
		}
	case *ParenNode:
		if y := rewrite(x.X, f); y != x.X {
			c := *x
			c.X = y
			n = &c
		}
	case *CallNode:
		if args, changed := rewriteList(x.Args, f); changed {
			c := *x
			c.Args = args
			n = &c
		}
	case *InvokeNode:
		fn := rewrite(x.Fn, f)
		args, changed := rewriteList(x.Args, f)
		if changed || fn != x.Fn {
			c := *x
			c.Fn, c.Args = fn, args
			n = &c
		}
	}
	return f(n)
}

func rewriteList(list []Node, f func(Node) Node) ([]Node, bool) {
	var out []Node
	for i, x := range list {
		if y := rewrite(x, f); y != x {
			if out == nil {
				out = slices.Clone(list)
			}
			out[i] = y
		}
	}
	if out == nil {
		return list, false
	}
	return out, true
}

func (f *Formula) with(fn func(Node) Node) *Formula {
	root := rewrite(f.Root, fn)
	if root == f.Root {
		return f
	}
	return &Formula{Root: root, Array: f.Array}
}

func refError(at Pos) Node { return &ErrorLit{Pos: at, Code: ErrorRef} }

// Shift returns the formula as it reads after being copied dRow rows down and
// dCol columns to the right, as when filling or expanding a shared formula:
// relative references move and absolute ones stay. A reference pushed off the
// sheet becomes #REF!. It returns f itself when nothing changes.
func (f *Formula) Shift(dRow, dCol int) *Formula {
	if dRow == 0 && dCol == 0 {
		return f
	}
	return f.with(shifter(dRow, dCol, false))
}

// shiftWrapped moves relative references around the edges of the sheet, which
// is how the formulas of defined names are stored.
func (f *Formula) shiftWrapped(dRow, dCol int) Node {
	if dRow == 0 && dCol == 0 {
		return f.Root
	}
	return rewrite(f.Root, shifter(dRow, dCol, true))
}

func shifter(dRow, dCol int, around bool) func(Node) Node {
	return func(n Node) Node {
		r, ok := n.(*RefNode)
		if !ok {
			return n
		}
		out := *r
		ok = true
		move := func(v *int, d, limit int) {
			*v += d
			if around {
				*v = wrap(*v, limit)
			} else if *v < 1 || *v > limit {
				ok = false
			}
		}
		for _, c := range [...]*CellRef{&out.From, &out.To} {
			if r.Shape != RefColumns && !c.AbsRow {
				move(&c.Row, dRow, MaxRows)
			}
			if r.Shape != RefRows && !c.AbsColumn {
				move(&c.Column, dCol, MaxColumns)
			}
			if r.Shape == RefCell {
				out.To = out.From
				break
			}
		}
		if !ok {
			return refError(r.Pos)
		}
		if out == *r {
			return n
		}
		return &out
	}
}

// Edit is a change to a workbook that references must follow: [InsertRows],
// [DeleteRows], [InsertColumns], [DeleteColumns], [RemapRows], [RemapColumns],
// [MoveCells], [RenameSheet],
// [DeleteSheet], [MoveSheet], [RenameName], [RenameTable],
// [RenameTableColumn], [DeleteTableColumns] or [ConvertTable].
type Edit interface{ edit() }

// InsertRows inserts Count rows above row Row of a sheet.
type InsertRows struct {
	Sheet      string
	Row, Count int
}

// DeleteRows deletes Count rows of a sheet starting at row Row.
type DeleteRows struct {
	Sheet      string
	Row, Count int
}

// InsertColumns inserts Count columns left of column Column of a sheet.
type InsertColumns struct {
	Sheet         string
	Column, Count int
}

// DeleteColumns deletes Count columns of a sheet starting at column Column.
type DeleteColumns struct {
	Sheet         string
	Column, Count int
}

// MoveCells cuts the block From and pastes it with its top-left corner at
// ToRow, ToColumn of ToSheet ("" for the same sheet). References to cells inside
// the block follow it, and references into cells that are overwritten become
// #REF!.
type MoveCells struct {
	From            Area
	ToSheet         string
	ToRow, ToColumn int
}

// RenameSheet renames a sheet.
type RenameSheet struct{ From, To string }

// DeleteSheet removes a sheet. References to it become #REF!. A 3-D reference
// that starts or ends at the sheet shrinks to the next one inwards when Order
// lists the sheets in tab order, as they were before the deletion.
type DeleteSheet struct {
	Sheet string
	Order []string
}

func (InsertRows) edit()    {}
func (DeleteRows) edit()    {}
func (InsertColumns) edit() {}
func (DeleteColumns) edit() {}
func (MoveCells) edit()     {}
func (RenameSheet) edit()   {}
func (DeleteSheet) edit()   {}

// Adjust returns the formula as Excel rewrites it for an edit of the
// workbook. host is the sheet the formula is on, which is what references
// without a sheet name point to. References to other workbooks are left
// alone. A 3-D reference follows edits of sheets only: as in Excel, inserting
// or deleting rows or columns of one of its sheets leaves it as it is.
// Structured references and names change only with the edits of tables and
// names. changed is false, and the result is f, when nothing is affected.
// Inserting a sheet changes no formula text: a 3-D reference takes in the new
// sheet by its position.
func (f *Formula) Adjust(host string, e Edit) (adjusted *Formula, changed bool) {
	switch e := e.(type) {
	case RenameName:
		out := f.renameName(host, e)
		return out, out != f
	case RenameTable, RenameTableColumn, DeleteTableColumns, ConvertTable:
		out := f.adjustTable(host, e)
		return out, out != f
	}
	out := f.with(func(n Node) Node {
		switch x := n.(type) {
		case *RefNode:
			return adjustRef(x, host, e)
		case *NameNode:
			if spec, ok := adjustSheet(x.Sheet, e); !ok {
				return refError(x.Pos)
			} else if spec != x.Sheet {
				c := *x
				c.Sheet = spec
				return &c
			}
		case *ErrorLit:
			if spec, ok := adjustSheet(x.Sheet, e); !ok {
				return refError(x.Pos)
			} else if spec != x.Sheet {
				c := *x
				c.Sheet = spec
				return &c
			}
		}
		return n
	})
	return out, out != f
}

// adjustSheet applies the sheet edits to a sheet prefix; false means the
// sheet is gone.
func adjustSheet(s SheetSpec, e Edit) (SheetSpec, bool) {
	if x, ok := e.(Externalize); ok {
		return x.adjust(s), true
	}
	if s.Book != "" || s.First == "" {
		return s, true
	}
	switch e := e.(type) {
	case MoveSheet:
		return e.adjust(s), true
	case RenameSheet:
		if strings.EqualFold(s.First, e.From) {
			s.First = e.To
		}
		if strings.EqualFold(s.Last, e.From) {
			s.Last = e.To
		}
	case DeleteSheet:
		first, last := strings.EqualFold(s.First, e.Sheet), s.Last != "" && strings.EqualFold(s.Last, e.Sheet)
		if !first && !last {
			return s, true
		}
		if s.Last == "" || first && last {
			return s, false
		}
		index := func(name string) int {
			return slices.IndexFunc(e.Order, func(o string) bool { return strings.EqualFold(o, name) })
		}
		i, j := index(s.First), index(s.Last)
		if i < 0 || j < 0 || i == j {
			return s, false
		}
		step := 1
		if i > j {
			step = -1
		}
		if first {
			s.First = e.Order[i+step]
		} else {
			s.Last = e.Order[j-step]
		}
		if strings.EqualFold(s.First, s.Last) {
			s.Last = ""
		}
	}
	return s, true
}

func adjustRef(r *RefNode, host string, e Edit) Node {
	switch e.(type) {
	case RenameSheet, DeleteSheet, MoveSheet, Externalize:
		spec, ok := adjustSheet(r.Sheet, e)
		if !ok {
			// Excel keeps the cells of a reference whose sheet was deleted.
			if _, deleted := e.(DeleteSheet); deleted && r.Sheet.Book == "" {
				cells := *r
				cells.Sheet = SheetSpec{}
				return &ErrorLit{Pos: r.Pos, Code: ErrorRef, Cells: &cells}
			}
			return refError(r.Pos)
		}
		if spec == r.Sheet {
			return r
		}
		out := *r
		out.Sheet = spec
		return &out
	}
	if r.Sheet.Book != "" || r.Sheet.Last != "" {
		return r
	}
	sheet := r.Sheet.First
	if sheet == "" {
		sheet = host
	}
	out := *r
	if out.Shape == RefCell {
		out.To = out.From
	}
	ok := true
	switch e := e.(type) {
	case InsertRows:
		if strings.EqualFold(sheet, e.Sheet) && out.Shape != RefColumns {
			ok = insert(&out.From.Row, &out.To.Row, e.Row, e.Count, MaxRows)
		}
	case DeleteRows:
		if strings.EqualFold(sheet, e.Sheet) && out.Shape != RefColumns {
			ok = remove(&out.From.Row, &out.To.Row, e.Row, e.Count)
		}
	case InsertColumns:
		if strings.EqualFold(sheet, e.Sheet) && out.Shape != RefRows {
			ok = insert(&out.From.Column, &out.To.Column, e.Column, e.Count, MaxColumns)
		}
	case DeleteColumns:
		if strings.EqualFold(sheet, e.Sheet) && out.Shape != RefRows {
			ok = remove(&out.From.Column, &out.To.Column, e.Column, e.Count)
		}
	case MoveCells:
		return moveRef(r, sheet, host, e)
	case RemapRows:
		if strings.EqualFold(sheet, e.Sheet) && out.Shape != RefColumns {
			ok = remap(&out.From.Row, &out.To.Row, r.Shape == RefCell, e.Map)
		}
	case RemapColumns:
		if strings.EqualFold(sheet, e.Sheet) && out.Shape != RefRows {
			ok = remap(&out.From.Column, &out.To.Column, r.Shape == RefCell, e.Map)
		}
	}
	if !ok {
		// Excel keeps the sheet a lost reference named: Data!#REF!.
		return &ErrorLit{Pos: r.Pos, Sheet: r.Sheet, Code: ErrorRef}
	}
	if out.From == r.From && (r.Shape == RefCell || out.To == r.To) {
		return r
	}
	return &out
}

// insert moves the two ends of a span for n rows or columns inserted before
// at.
func insert(a, b *int, at, n, limit int) bool {
	lo, hi := a, b
	if *lo > *hi {
		lo, hi = hi, lo
	}
	if n <= 0 || *hi < at {
		return true
	}
	if *lo >= at {
		*lo += n
	}
	*hi = min(*hi+n, limit)
	return *lo <= limit
}

// remove shrinks or moves a span for n rows or columns deleted from at.
func remove(a, b *int, at, n int) bool {
	lo, hi := a, b
	if *lo > *hi {
		lo, hi = hi, lo
	}
	end := at + n - 1
	if n <= 0 || *hi < at {
		return true
	}
	if *lo >= at && *hi <= end {
		return false
	}
	switch {
	case *lo > end:
		*lo -= n
	case *lo >= at:
		*lo = at
	}
	if *hi <= end {
		*hi = at - 1
	} else {
		*hi -= n
	}
	return true
}

func moveRef(r *RefNode, sheet, host string, e MoveCells) Node {
	to := r.To
	if r.Shape == RefCell {
		to = r.From
	}
	area := Area{Row1: min(r.From.Row, to.Row), Column1: min(r.From.Column, to.Column), Row2: max(r.From.Row, to.Row), Column2: max(r.From.Column, to.Column)}
	switch r.Shape {
	case RefRows:
		area.Column1, area.Column2 = 1, MaxColumns
	case RefColumns:
		area.Row1, area.Row2 = 1, MaxRows
	}
	inside := func(b Area) bool {
		return area.Row1 >= b.Row1 && area.Row2 <= b.Row2 && area.Column1 >= b.Column1 && area.Column2 <= b.Column2
	}
	dest := e.ToSheet
	if dest == "" {
		dest = e.From.Sheet
	}
	dRow, dCol := e.ToRow-e.From.Row1, e.ToColumn-e.From.Column1
	switch {
	case strings.EqualFold(sheet, e.From.Sheet) && inside(e.From):
		out := *r
		for _, c := range [...]*CellRef{&out.From, &out.To} {
			if r.Shape != RefColumns {
				c.Row += dRow
			}
			if r.Shape != RefRows {
				c.Column += dCol
			}
			if r.Shape == RefCell {
				out.To = out.From
				break
			}
		}
		if !strings.EqualFold(dest, e.From.Sheet) {
			// The formula may name the sheet it is on; leave that out as
			// Excel does when it was left out before.
			if r.Sheet.First != "" || !strings.EqualFold(dest, host) {
				out.Sheet.First = dest
			}
		}
		if out == *r {
			return r
		}
		return &out
	case strings.EqualFold(sheet, dest) && inside(Area{Row1: e.ToRow, Column1: e.ToColumn, Row2: e.From.Row2 + dRow, Column2: e.From.Column2 + dCol}):
		return refError(r.Pos)
	}
	return r
}

// Precedents returns what the formula refers to, in source order: its
// *[RefNode], *[TableNode] and *[PathNode] nodes and a *[NameNode] for every
// defined name it uses, including names used as functions. Names bound by LET
// and LAMBDA are left out. References made while evaluating, by INDIRECT or
// OFFSET for instance, are reported to the resolver's [Observer].
func (f *Formula) Precedents() []Node {
	var out []Node
	// A function's name written alone is a defined name, unless it stands where
	// a function is wanted, as in MAP(x,ABS).
	functionValues := map[*NameNode]bool{}
	var walk func(n Node, bound []string)
	walk = func(n Node, bound []string) {
		isBound := func(name string) bool {
			return slices.ContainsFunc(bound, func(s string) bool { return strings.EqualFold(s, name) })
		}
		Walk(n, func(n Node) bool {
			switch x := n.(type) {
			case *RefNode, *TableNode, *PathNode:
				out = append(out, n)
			case *NameNode:
				if !x.Sheet.IsZero() || !isBound(x.Name) && !functionValues[x] {
					out = append(out, n)
				}
			case *CallNode:
				upper := strings.ToUpper(x.Name)
				if i := functionArg(upper, len(x.Args)); i >= 0 {
					if name, ok := x.Args[i].(*NameNode); ok && builtins[strings.ToUpper(name.Name)] != nil {
						functionValues[name] = true
					}
				}
				if upper != "LET" && upper != "LAMBDA" {
					if builtins[upper] == nil && StoragePrefix(upper) == "" && !isBound(x.Name) {
						out = append(out, &NameNode{Pos: x.Pos, Name: x.Name})
					}
					return true
				}
				inner := slices.Clone(bound)
				for i, a := range x.Args {
					name, ok := a.(*NameNode)
					if ok && i < len(x.Args)-1 && (upper == "LAMBDA" || i%2 == 0) {
						if upper == "LAMBDA" {
							inner = append(inner, name.Name)
						}
						continue
					}
					walk(a, inner)
					if upper == "LET" && i%2 == 1 {
						if name, ok := x.Args[i-1].(*NameNode); ok {
							inner = append(inner, name.Name)
						}
					}
				}
				return false
			}
			return true
		})
	}
	walk(f.Root, nil)
	return out
}

// functionArg is the index of the argument that takes a function in a call of
// name with n arguments, or -1.
func functionArg(name string, n int) int {
	i := -1
	switch name {
	case "MAP":
		i = n - 1
	case "BYROW", "BYCOL":
		i = 1
	case "REDUCE", "SCAN", "MAKEARRAY", "GROUPBY":
		i = 2
	case "PIVOTBY":
		i = 3
	}
	if i >= n {
		return -1
	}
	return i
}
