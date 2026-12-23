package spreadsheet

import (
	"cmp"
	"iter"
	"math"
	"slices"
	"strconv"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// colRun is one col element: settings shared by the columns min to max.
type colRun struct {
	min, max    int
	width       float64
	style       int
	outline     int
	hasWidth    bool
	customWidth bool
	hidden      bool
	bestFit     bool
	collapsed   bool
	phonetic    bool
	extra       []string // other attributes, name and value
}

func (s *Sheet) readColumns(root markup.Node) []colRun {
	var out []colRun
	var invalid []markup.Node
	for cols := range root.Elements() {
		if !cols.Is(nsMain, "cols") {
			continue
		}
		for n := range cols.Elements() {
			if !n.Is(nsMain, "col") {
				continue
			}
			var c colRun
			for a := range n.Attrs() {
				if a.Prefix != "" {
					c.extra = append(c.extra, a.Prefix+":"+a.Name.Local, a.Value)
					continue
				}
				switch a.Name.Local {
				case "min":
					c.min, _ = strconv.Atoi(a.Value)
				case "max":
					c.max, _ = strconv.Atoi(a.Value)
				case "width":
					w, err := strconv.ParseFloat(a.Value, 64)
					c.width, c.hasWidth = w, err == nil
				case "style":
					c.style, _ = strconv.Atoi(a.Value)
				case "outlineLevel":
					c.outline, _ = strconv.Atoi(a.Value)
				case "customWidth":
					c.customWidth = isTrue(a.Value)
				case "hidden":
					c.hidden = isTrue(a.Value)
				case "bestFit":
					c.bestFit = isTrue(a.Value)
				case "collapsed":
					c.collapsed = isTrue(a.Value)
				case "phonetic":
					c.phonetic = isTrue(a.Value)
				case "xmlns":
				default:
					c.extra = append(c.extra, a.Name.Local, a.Value)
				}
			}
			if c.min < 1 || c.max > MaxColumns || c.min > c.max {
				s.defect("xlsx.column-range", diag.Dropped, "a column setting has no range of columns of the sheet", Ref{})
				invalid = append(invalid, n)
				continue
			}
			if len(out) < MaxColumns {
				out = append(out, c)
			}
		}
	}
	for _, n := range invalid {
		parent := n.Parent()
		n.Remove()
		recount(parent)
	}
	slices.SortStableFunc(out, func(a, b colRun) int { return cmp.Compare(a.min, b.min) })
	return out
}

func (c colRun) elem() *elem {
	e := el("col").num("min", c.min).num("max", c.max)
	if c.hasWidth {
		e.set("width", strconv.FormatFloat(c.width, 'f', -1, 64))
	}
	if c.style != 0 {
		e.num("style", c.style)
	}
	e.flag("hidden", c.hidden).flag("bestFit", c.bestFit).flag("customWidth", c.customWidth).flag("phonetic", c.phonetic)
	if c.outline != 0 {
		e.num("outlineLevel", c.outline)
	}
	e.flag("collapsed", c.collapsed)
	e.attrs = append(e.attrs, c.extra...)
	return e
}

// writeColumns puts the column runs into the frame.
func (s *Sheet) writeColumns() error {
	root := s.frame.Root()
	if len(s.cols) == 0 {
		removeChild(root, "cols")
		s.changed()
		return nil
	}
	e := el("cols")
	for _, c := range s.cols {
		e.add(c.elem())
	}
	_, err := replaceChild(root, worksheetOrder, e)
	s.changed()
	return err
}

func (s *Sheet) columnInfo(col int) colRun {
	i, ok := slices.BinarySearchFunc(s.cols, col, func(c colRun, col int) int {
		switch {
		case c.max < col:
			return -1
		case c.min > col:
			return 1
		}
		return 0
	})
	if ok {
		return s.cols[i]
	}
	return colRun{min: col, max: col}
}

// editColumn changes the settings of one column.
func (s *Sheet) editColumn(col int, f func(*colRun)) error {
	one := s.columnInfo(col)
	i := 0
	for i < len(s.cols) && s.cols[i].max < col {
		i++
	}
	var pieces []colRun
	replace := 0
	if i < len(s.cols) && s.cols[i].min <= col {
		old := s.cols[i]
		replace = 1
		if old.min < col {
			left := old
			left.max = col - 1
			pieces = append(pieces, left)
		}
		one.min, one.max = col, col
		f(&one)
		pieces = append(pieces, one)
		if old.max > col {
			right := old
			right.min = col + 1
			pieces = append(pieces, right)
		}
	} else {
		f(&one)
		pieces = append(pieces, one)
	}
	s.cols = slices.Replace(s.cols, i, i+replace, pieces...)
	// A run with no settings says nothing.
	s.cols = slices.DeleteFunc(s.cols, func(c colRun) bool {
		return !c.hasWidth && c.style == 0 && c.outline == 0 && !c.hidden && !c.collapsed && !c.bestFit &&
			!c.phonetic && len(c.extra) == 0
	})
	return s.writeColumns()
}

// Column is the settings of one column of a worksheet.
type Column struct {
	s *Sheet
	n int
}

// Column returns column n, from 1.
func (s *Sheet) Column(n int) Column { return Column{s, n} }

func (c Column) info() colRun {
	if !c.s.ok() || c.n < 1 || c.n > MaxColumns {
		return colRun{}
	}
	return c.s.columnInfo(c.n)
}

func (c Column) edit(f func(*colRun)) error {
	if c.n < 1 || c.n > MaxColumns {
		return invalid("xlsx.invalid-reference", "there is no such column")
	}
	if err := c.s.Load(); err != nil {
		return err
	}
	return c.s.editColumn(c.n, f)
}

// Columns iterates, from the left, over the columns that have settings of
// their own.
func (s *Sheet) Columns() iter.Seq[Column] {
	return func(yield func(Column) bool) {
		if !s.ok() {
			return
		}
		last := 0
		for _, run := range slices.Clone(s.cols) {
			// Runs that overlap give each column once.
			for n := max(run.min, last+1); n <= run.max; n++ {
				last = n
				if !yield(Column{s, n}) {
					return
				}
			}
		}
	}
}

// Number returns the number of the column, from 1.
func (c Column) Number() int { return c.n }

// WidthChars returns the width the column is given, in widths of the digit 0
// of the default font including padding (ECMA-376 Part 1, 18.3.1.13). It
// reports false for a column of the default width.
func (c Column) WidthChars() (float64, bool) {
	i := c.info()
	return i.width, i.hasWidth
}

// SetWidthChars sets the width, at most 255.
func (c Column) SetWidthChars(w float64) error {
	if !(w >= 0 && w <= 255) {
		return invalid("xlsx.column-width", "a column is 0 to 255 characters wide")
	}
	return c.edit(func(r *colRun) { r.width, r.hasWidth, r.customWidth = w, true, true })
}

// Hidden reports whether the column is hidden.
func (c Column) Hidden() bool { return c.info().hidden }

// SetHidden hides or shows the column.
func (c Column) SetHidden(v bool) error {
	return c.edit(func(r *colRun) {
		r.hidden = v
		if !r.hasWidth {
			r.width, r.hasWidth = defaultColumnWidth, true
		}
	})
}

const defaultColumnWidth = 9.140625

// Collapsed reports whether the column closes a collapsed group.
func (c Column) Collapsed() bool { return c.info().collapsed }

// OutlineLevel returns the grouping level of the column, 0 for none.
func (c Column) OutlineLevel() int { return c.info().outline }

// SetOutlineLevel sets the grouping level, 0 to 7.
func (c Column) SetOutlineLevel(level int) error {
	if level < 0 || level > 7 {
		return invalid("xlsx.outline-level", "an outline level is 0 to 7")
	}
	return c.edit(func(r *colRun) { r.outline = level })
}

// StyleIndex returns the cell format of the column, and whether it has one.
func (c Column) StyleIndex() (int, bool) {
	i := c.info()
	return i.style, i.style != 0
}

// SetStyle gives the column, and the cells already used in it, a style.
func (c Column) SetStyle(st Style) error {
	if err := c.s.Load(); err != nil {
		return err
	}
	id, err := c.s.wb.Styles().Add(st)
	if err != nil {
		return err
	}
	if err := c.edit(func(r *colRun) {
		r.style = id
		if !r.hasWidth {
			r.width, r.hasWidth = defaultColumnWidth, true
		}
	}); err != nil {
		return err
	}
	for i := range c.s.data.rows {
		r := &c.s.data.rows[i]
		if j, ok := r.find(c.n); ok {
			r.cells[j].style = uint32(id)
		}
	}
	return nil
}

// Row is one row of a worksheet.
type Row struct {
	s *Sheet
	n int
}

// Row returns row n, from 1.
func (s *Sheet) Row(n int) Row { return Row{s, n} }

// Number returns the number of the row, from 1.
func (r Row) Number() int { return r.n }

// Cells iterates over the used cells of the row, left to right.
func (r Row) Cells() iter.Seq[Cell] {
	return func(yield func(Cell) bool) {
		if !r.s.ok() {
			return
		}
		x := r.s.data.row(r.n)
		if x == nil {
			return
		}
		for _, c := range x.cells {
			if !yield(Cell{s: r.s, ref: Ref{r.n, int(c.col)}}) {
				return
			}
		}
	}
}

func (r Row) ext() rowExt {
	if r.s.ok() {
		if x := r.s.data.row(r.n); x != nil && x.ext != nil {
			return *x.ext
		}
	}
	return rowExt{}
}

func (r Row) edit(f func(*rowExt)) error {
	if r.n < 1 || r.n > MaxRows {
		return invalid("xlsx.invalid-reference", "there is no such row")
	}
	if err := r.s.Load(); err != nil {
		return err
	}
	f(r.s.data.makeRow(r.n).extra())
	r.s.changed()
	return nil
}

// HeightPoints returns the height the row is given. It reports false for a row
// of the default height.
func (r Row) HeightPoints() (float64, bool) {
	e := r.ext()
	return e.height, e.hasHeight
}

// CustomHeight reports whether the height of the row was set by hand, so that
// it stands whatever the row holds. A height without it is one a program fitted
// to the row, and may fit again.
func (r Row) CustomHeight() bool { return r.ext().customHeight }

// SetHeightPoints sets the height, at most 409.5 points.
func (r Row) SetHeightPoints(h float64) error {
	if !(h >= 0 && h <= 409.5) || math.IsNaN(h) {
		return invalid("xlsx.row-height", "a row is 0 to 409.5 points high")
	}
	return r.edit(func(e *rowExt) { e.height, e.hasHeight, e.customHeight = h, true, true })
}

// Hidden reports whether the row is hidden.
func (r Row) Hidden() bool { return r.ext().hidden }

// SetHidden hides or shows the row.
func (r Row) SetHidden(v bool) error {
	err := r.edit(func(e *rowExt) { e.hidden = v })
	if err == nil {
		// SUBTOTAL and AGGREGATE see which rows are hidden.
		r.s.wb.stale()
	}
	return err
}

// Collapsed reports whether the row closes a collapsed group.
func (r Row) Collapsed() bool { return r.ext().collapsed }

// OutlineLevel returns the grouping level of the row, 0 for none.
func (r Row) OutlineLevel() int { return int(r.ext().outline) }

// SetOutlineLevel sets the grouping level, 0 to 7.
func (r Row) SetOutlineLevel(level int) error {
	if level < 0 || level > 7 {
		return invalid("xlsx.outline-level", "an outline level is 0 to 7")
	}
	return r.edit(func(e *rowExt) { e.outline = uint8(level) })
}

// StyleIndex returns the cell format of the row, and whether it has one.
func (r Row) StyleIndex() (int, bool) {
	if e := r.ext(); e.customFormat {
		return int(e.style), true
	}
	return 0, false
}

// SetStyle gives the row, and the cells already used in it, a style.
func (r Row) SetStyle(st Style) error {
	if err := r.s.Load(); err != nil {
		return err
	}
	id, err := r.s.wb.Styles().Add(st)
	if err != nil {
		return err
	}
	if err := r.edit(func(e *rowExt) { e.style, e.customFormat = uint32(id), true }); err != nil {
		return err
	}
	x := r.s.data.row(r.n)
	for i := range x.cells {
		x.cells[i].style = uint32(id)
	}
	return nil
}
