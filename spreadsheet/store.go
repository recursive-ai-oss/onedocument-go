package spreadsheet

import (
	"cmp"
	"slices"
)

// The kinds of a stored cell.
const (
	kEmpty  uint8 = iota // no value, perhaps a style or a formula
	kNumber              // bits is the float64
	kShared              // bits is an index into the shared string table
	kStr                 // t="str": bits is an index into the sheet's pool
	kInline              // t="inlineStr": likewise
	kBool                // bits is 0 or 1
	kError               // bits is an index into the pool
	kDate                // t="d": bits is an index into the pool
)

// cell is one used cell: 16 bytes.
type cell struct {
	bits  uint64
	style uint32
	col   uint16
	kind  uint8
}

// row holds the used cells of one row in column order.
type row struct {
	num   int32
	cells []cell
	// formulas is nil, or parallel to cells: 0 for none, else the index of
	// the formula record plus one.
	formulas []uint32
	ext      *rowExt
}

// rowExt is what only some rows have.
type rowExt struct {
	height       float64
	style        uint32
	outline      uint8
	hasHeight    bool
	customHeight bool
	customFormat bool
	hidden       bool
	collapsed    bool
	thickTop     bool
	thickBot     bool
	phonetic     bool
	// attrs, children and before are markup this package does not read:
	// attributes of the row, children of it, and content of sheetData that
	// stands before it.
	attrs    string
	children string
	before   string
	cells    map[uint16]cellExtra
}

// cellExtra is the unread markup of one cell.
type cellExtra struct{ attrs, children string }

// formula is the content of an f element. Equal ones are stored once.
type formula struct {
	text  string
	kind  FormulaKind
	ref   string
	si    int32  // shared group, or -1
	attrs string // other attributes, as written
}

// pooled is a string held by one sheet: an inline or formula string, an error
// or a date. rich is the content of its is element when that is more than
// plain text.
type pooled struct{ text, rich string }

type store struct {
	rows     []row
	formulas []formula
	findex   map[formula]uint32
	pool     []pooled
	pindex   map[pooled]uint32
	count    int    // cells
	tail     string // unread content of sheetData after the last row
	// arrays are the ranges of the array and data table formulas.
	arrays []Range
	slab   []cell
}

func (s *store) intern(f formula) uint32 {
	if id, ok := s.findex[f]; ok {
		return id
	}
	if s.findex == nil {
		s.findex = map[formula]uint32{}
	}
	s.formulas = append(s.formulas, f)
	id := uint32(len(s.formulas))
	s.findex[f] = id
	return id
}

func (s *store) formula(id uint32) formula { return s.formulas[id-1] }

func (s *store) addString(p pooled) uint64 {
	if id, ok := s.pindex[p]; ok {
		return uint64(id)
	}
	if s.pindex == nil {
		s.pindex = map[pooled]uint32{}
	}
	id := uint32(len(s.pool))
	s.pool = append(s.pool, p)
	s.pindex[p] = id
	return uint64(id)
}

// find returns the position of row n, or where it would be inserted.
func (s *store) find(n int) (int, bool) {
	// The common case is appending.
	if l := len(s.rows); l == 0 || int(s.rows[l-1].num) < n {
		return l, false
	}
	// Most sheets have no gaps, which puts a row at its distance from the first.
	if i := n - int(s.rows[0].num); i >= 0 && i < len(s.rows) && int(s.rows[i].num) == n {
		return i, true
	}
	return slices.BinarySearchFunc(s.rows, n, func(r row, n int) int { return cmp.Compare(int(r.num), n) })
}

func (s *store) row(n int) *row {
	if i, ok := s.find(n); ok {
		return &s.rows[i]
	}
	return nil
}

func (s *store) makeRow(n int) *row {
	i, ok := s.find(n)
	if !ok {
		s.rows = slices.Insert(s.rows, i, row{num: int32(n)})
	}
	return &s.rows[i]
}

func (r *row) find(col int) (int, bool) {
	if l := len(r.cells); l == 0 || int(r.cells[l-1].col) < col {
		return l, false
	}
	if i := col - int(r.cells[0].col); i >= 0 && i < len(r.cells) && int(r.cells[i].col) == col {
		return i, true
	}
	return slices.BinarySearchFunc(r.cells, col, func(c cell, col int) int { return cmp.Compare(int(c.col), col) })
}

// lookup returns the cell at a position and its formula id, or nil.
func (s *store) lookup(ref Ref) (*cell, uint32) {
	r := s.row(ref.Row)
	if r == nil {
		return nil, 0
	}
	i, ok := r.find(ref.Column)
	if !ok {
		return nil, 0
	}
	if r.formulas != nil {
		return &r.cells[i], r.formulas[i]
	}
	return &r.cells[i], 0
}

// make returns the row and index of a cell, adding it with the given style if
// it is not there.
func (s *store) make(ref Ref, style uint32) (*row, int) {
	r := s.makeRow(ref.Row)
	i, ok := r.find(ref.Column)
	if !ok {
		r.cells = slices.Insert(r.cells, i, cell{col: uint16(ref.Column), style: style})
		if r.formulas != nil {
			r.formulas = slices.Insert(r.formulas, i, 0)
		}
		s.count++
	}
	return r, i
}

func (r *row) formulaAt(i int) uint32 {
	if r.formulas == nil {
		return 0
	}
	return r.formulas[i]
}

func (r *row) setFormula(i int, id uint32) {
	if r.formulas == nil {
		if id == 0 {
			return
		}
		r.formulas = make([]uint32, len(r.cells))
	}
	r.formulas[i] = id
}

func (s *store) remove(ref Ref) {
	r := s.row(ref.Row)
	if r == nil {
		return
	}
	i, ok := r.find(ref.Column)
	if !ok {
		return
	}
	r.cells = slices.Delete(r.cells, i, i+1)
	if r.formulas != nil {
		r.formulas = slices.Delete(r.formulas, i, i+1)
	}
	if r.ext != nil {
		delete(r.ext.cells, uint16(ref.Column))
	}
	s.count--
}

// load stores the cells of a row just read, sharing one large allocation
// between many rows.
func (s *store) load(cells []cell) []cell {
	if len(s.slab)+len(cells) > cap(s.slab) {
		s.slab = make([]cell, 0, max(4096, len(cells)))
	}
	at := len(s.slab)
	s.slab = append(s.slab, cells...)
	return s.slab[at:len(s.slab):len(s.slab)]
}

func (r *row) extra() *rowExt {
	if r.ext == nil {
		r.ext = &rowExt{}
	}
	return r.ext
}

// bounds returns the range covering the cells.
func (s *store) bounds() (Range, bool) {
	var g Range
	found := false
	for i := range s.rows {
		r := &s.rows[i]
		if len(r.cells) == 0 {
			continue
		}
		first, last := int(r.cells[0].col), int(r.cells[len(r.cells)-1].col)
		if !found {
			g = Range{Ref{int(r.num), first}, Ref{int(r.num), last}}
			found = true
			continue
		}
		g.To.Row = int(r.num)
		g.From.Column, g.To.Column = min(g.From.Column, first), max(g.To.Column, last)
	}
	return g, found
}

// clone returns a copy that shares nothing that can be changed.
func (s *store) clone() store {
	c := store{
		rows:     slices.Clone(s.rows),
		formulas: slices.Clone(s.formulas),
		pool:     slices.Clone(s.pool),
		count:    s.count,
		tail:     s.tail,
		arrays:   slices.Clone(s.arrays),
	}
	for i, f := range c.formulas {
		if c.findex == nil {
			c.findex = map[formula]uint32{}
		}
		c.findex[f] = uint32(i + 1)
	}
	for i, p := range c.pool {
		if c.pindex == nil {
			c.pindex = map[pooled]uint32{}
		}
		c.pindex[p] = uint32(i)
	}
	for i := range c.rows {
		r := &c.rows[i]
		r.cells = slices.Clone(r.cells)
		r.formulas = slices.Clone(r.formulas)
		if r.ext != nil {
			e := *r.ext
			if e.cells != nil {
				m := make(map[uint16]cellExtra, len(e.cells))
				for k, v := range e.cells {
					m[k] = v
				}
				e.cells = m
			}
			r.ext = &e
		}
	}
	return c
}
