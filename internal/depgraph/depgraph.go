// Package depgraph holds what a recalculation needs to know about which
// formulas read which cells, without a record per cell of a range: a formula's
// inputs stay rectangles throughout. A node is a formula, known by a number.
package depgraph

import (
	"cmp"
	"math"
	"math/bits"
	"slices"
)

// Rect is a block of cells of one sheet, rows and columns 1-based and
// inclusive.
type Rect struct {
	Sheet, Row1, Row2 int32
	Col1, Col2        uint16
}

// Contains reports whether every cell of o is in r.
func (r Rect) Contains(o Rect) bool {
	return r.Sheet == o.Sheet && r.Row1 <= o.Row1 && r.Row2 >= o.Row2 && r.Col1 <= o.Col1 && r.Col2 >= o.Col2
}

// column lists, from the top, the cells of one column that nodes fill.
type column struct {
	col        uint16
	row1, row2 []int32
	node       []int32
}

// span returns the positions of the entries that share a row with [r1, r2].
func (c *column) span(r1, r2 int32) (lo, hi int) {
	lo, _ = slices.BinarySearch(c.row2, r1)
	hi, found := slices.BinarySearch(c.row1, r2)
	if found {
		hi++
	}
	return lo, max(lo, hi)
}

// Owners says which node fills each cell.
type Owners struct {
	sheets []([]column) // by sheet, in column order
}

// Output is the block a node fills.
type Output struct {
	Node int32
	Rect Rect
}

// NewOwners indexes the outputs, which must be in order of sheet and first
// row. Where two claim a cell the earlier one keeps it.
func NewOwners(sheets int, outputs []Output) *Owners {
	o := &Owners{make([][]column, sheets)}
	at := make([]map[uint16]int, sheets)
	for _, out := range outputs {
		s := out.Rect.Sheet
		if at[s] == nil {
			at[s] = map[uint16]int{}
		}
		for col := int(out.Rect.Col1); col <= int(out.Rect.Col2); col++ {
			i, ok := at[s][uint16(col)]
			if !ok {
				i = len(o.sheets[s])
				at[s][uint16(col)] = i
				o.sheets[s] = append(o.sheets[s], column{col: uint16(col)})
			}
			c := &o.sheets[s][i]
			if n := len(c.row2); n > 0 && c.row2[n-1] >= out.Rect.Row1 {
				continue
			}
			c.row1 = append(c.row1, out.Rect.Row1)
			c.row2 = append(c.row2, out.Rect.Row2)
			c.node = append(c.node, out.Node)
		}
	}
	for _, cols := range o.sheets {
		slices.SortFunc(cols, func(a, b column) int { return cmp.Compare(a.col, b.col) })
	}
	return o
}

// columns calls visit for the columns of the rectangle that hold nodes, with
// their position in the sheet's list.
func (o *Owners) columns(r Rect, visit func(i int, c *column) bool) {
	if r.Sheet < 0 || int(r.Sheet) >= len(o.sheets) {
		return
	}
	cols := o.sheets[r.Sheet]
	i, _ := slices.BinarySearchFunc(cols, r.Col1, func(c column, col uint16) int { return cmp.Compare(c.col, col) })
	for ; i < len(cols) && cols[i].col <= r.Col2; i++ {
		if !visit(i, &cols[i]) {
			return
		}
	}
}

// Owner returns the node that fills a cell.
func (o *Owners) Owner(sheet, row int32, col uint16) (node int32, ok bool) {
	o.columns(Rect{sheet, row, row, col, col}, func(_ int, c *column) bool {
		if lo, hi := c.span(row, row); lo < hi {
			node, ok = c.node[lo], true
		}
		return false
	})
	return node, ok
}

// tree is a segment tree over int32 that answers the largest value of a
// stretch.
type tree struct {
	n int
	v []int32
}

func newTree(n int) tree {
	t := tree{n, make([]int32, 2*n)}
	for i := range t.v {
		t.v[i] = math.MinInt32
	}
	return t
}

func (t tree) set(i int, v int32) {
	i += t.n
	t.v[i] = v
	for i > 1 {
		i >>= 1
		m := max(t.v[2*i], t.v[2*i+1])
		if t.v[i] == m {
			return
		}
		t.v[i] = m
	}
}

func (t tree) max(lo, hi int) int32 {
	m := int32(math.MinInt32)
	for lo, hi = lo+t.n, hi+t.n; lo < hi; lo, hi = lo>>1, hi>>1 {
		if lo&1 != 0 {
			m = max(m, t.v[lo])
			lo++
		}
		if hi&1 != 0 {
			hi--
			m = max(m, t.v[hi])
		}
	}
	return m
}

// Set marks some of the nodes of an [Owners], such as those still to be
// computed, and finds them by rectangle.
type Set struct {
	o    *Owners
	in   []uint64 // a bit for each node
	cols map[*column]*marks
}

// marks has a bit for each entry of a column that is marked, and in summary a
// bit for each word of those that is not zero, by which a long stretch without
// marks is passed over quickly.
type marks struct{ words, summary []uint64 }

func (m *marks) set(i int, on bool) {
	w := i / 64
	if on {
		m.words[w] |= 1 << (i % 64)
		m.summary[w/64] |= 1 << (w % 64)
		return
	}
	if m.words[w] &^= 1 << (i % 64); m.words[w] == 0 {
		m.summary[w/64] &^= 1 << (w % 64)
	}
}

// each calls visit for the marked entries from lo up to hi.
func (m *marks) each(lo, hi int, visit func(i int)) {
	for w := lo / 64; w*64 < hi; w++ {
		rest := m.summary[w/64] >> (w % 64)
		if rest == 0 {
			w |= 63
			continue
		}
		if w += bits.TrailingZeros64(rest); w*64 >= hi {
			return
		}
		for word := m.words[w]; word != 0; word &= word - 1 {
			if i := w*64 + bits.TrailingZeros64(word); i >= hi {
				return
			} else if i >= lo {
				visit(i)
			}
		}
	}
}

// NewSet returns the set of the given nodes, out of nodes numbered below n.
// Outputs are those the Owners were made from.
func (o *Owners) NewSet(n int, members []int32, output func(int32) Rect) *Set {
	s := &Set{o: o, in: make([]uint64, (n+63)/64), cols: map[*column]*marks{}}
	for _, m := range members {
		s.Add(m, output(m))
	}
	return s
}

func (s *Set) mark(node int32, r Rect, on bool) {
	s.o.columns(r, func(_ int, c *column) bool {
		m := s.cols[c]
		if m == nil {
			words := (len(c.node) + 63) / 64
			all := make([]uint64, words+(words+63)/64)
			m = &marks{all[:words], all[words:]}
			s.cols[c] = m
		}
		if lo, hi := c.span(r.Row1, r.Row2); lo < hi && c.node[lo] == node {
			m.set(lo, on)
		}
		return true
	})
}

// Add puts a node into the set.
func (s *Set) Add(node int32, output Rect) {
	if !s.Has(node) {
		s.in[node/64] |= 1 << (node % 64)
		s.mark(node, output, true)
	}
}

// Has reports whether the node is in the set.
func (s *Set) Has(node int32) bool { return s.in[node/64]&(1<<(node%64)) != 0 }

// Remove takes a node out of the set.
func (s *Set) Remove(node int32, output Rect) {
	if s.Has(node) {
		s.in[node/64] &^= 1 << (node % 64)
		s.mark(node, output, false)
	}
}

// Each calls visit for the members that fill a cell of the rectangle. A member
// that fills several columns of it is visited once per column. visit must not
// change the set.
func (s *Set) Each(r Rect, visit func(node int32)) {
	s.o.columns(r, func(_ int, c *column) bool {
		if m := s.cols[c]; m != nil {
			lo, hi := c.span(r.Row1, r.Row2)
			m.each(lo, hi, func(i int) { visit(c.node[i]) })
		}
		return true
	})
}

// Levels puts the members of a set, each given once, in the order they can be
// computed in, and returns their levels in that order. A member's level is one
// more than the highest level of the members it reads, so that those of one
// level do not read each other and can be computed at once. A member that is
// on a cycle of reads, or reads one that is, has the level -1. The members are
// sorted by level, those with -1 last, and by number within one.
//
// reads calls its argument for each rectangle the node reads; it must give the
// same rectangles every time. The work and the memory follow the number of
// members, not that of all nodes.
func (o *Owners) Levels(members []int32, output func(int32) Rect, reads func(node int32, yield func(Rect))) (level []int32) {
	const cyclic = math.MaxInt32
	const unseen, open, done = 0, 1, 2
	// Both are by position in members, as are the ids below.
	level = make([]int32, len(members))
	state := make([]uint8, len(members))
	// Only members are looked at, so the work follows how many there are and
	// not how long their columns are: another node has nothing to visit and is
	// at level 0. at holds the positions in a column that are members, next[i]
	// leads to the first of them at or after i that may not be visited yet, and
	// values holds their levels.
	type col struct {
		at     []int32
		id     []int32 // the member at each of them
		next   []int32
		values tree
	}
	cols := map[*column]*col{}
	for id, m := range members {
		r := output(m)
		o.columns(r, func(_ int, c *column) bool {
			if lo, hi := c.span(r.Row1, r.Row2); lo < hi && c.node[lo] == m {
				x := cols[c]
				if x == nil {
					x = &col{}
					cols[c] = x
				}
				x.at = append(x.at, int32(lo))
				x.id = append(x.id, int32(id))
			}
			return true
		})
	}
	for _, x := range cols {
		if !slices.IsSorted(x.at) {
			order := make([]uint64, len(x.at))
			for i := range order {
				order[i] = uint64(x.at[i])<<32 | uint64(x.id[i])
			}
			slices.Sort(order)
			for i, v := range order {
				x.at[i], x.id[i] = int32(v>>32), int32(uint32(v))
			}
		}
		x.next = make([]int32, len(x.at)+1)
		for i := range x.next {
			x.next[i] = int32(i)
		}
		// No level is below 0, so zeros stand for the members not done yet.
		x.values = tree{len(x.at), make([]int32, 2*len(x.at))}
	}
	// within narrows a stretch of a column to its members.
	within := func(x *col, c *column, r Rect) (lo, hi int) {
		lo, hi = c.span(r.Row1, r.Row2)
		lo, _ = slices.BinarySearch(x.at, int32(lo))
		hi, _ = slices.BinarySearch(x.at, int32(hi))
		return lo, hi
	}
	find := func(x *col, i int) int {
		for int(x.next[i]) != i {
			x.next[i] = x.next[x.next[i]]
			i = int(x.next[i])
		}
		return i
	}
	// setValue records the level of a member where its node stands.
	setValue := func(id, v int32) {
		node := members[id]
		r := output(node)
		o.columns(r, func(_ int, c *column) bool {
			if x := cols[c]; x != nil {
				if lo, hi := within(x, c, r); lo < hi && c.node[x.at[lo]] == node {
					x.values.set(lo, v)
				}
			}
			return true
		})
	}
	// A frame remembers how far through its reads a node has looked for members
	// still to be visited.
	type frame struct{ id, read, col int32 }
	var stack []frame
	// The two things asked of a node's reads. The functions are made once for
	// all nodes: reads is not known here, so each would be allocated.
	var f *frame
	var child, read, l int32
	// next finds a member the node reads that is still to be visited.
	next := func(r Rect) {
		at := read
		read++
		if child >= 0 || at < f.read {
			return
		}
		k := int32(0)
		o.columns(r, func(_ int, c *column) bool {
			if at == f.read && k < f.col {
				k++
				return true
			}
			if x := cols[c]; x != nil {
				lo, hi := within(x, c, r)
				for i := find(x, lo); i < hi; i = find(x, i+1) {
					if id := x.id[i]; state[id] == unseen {
						child, f.read, f.col = id, at, k
						return false
					}
					x.next[i] = int32(i + 1)
				}
			}
			k++
			return true
		})
	}
	// highest leaves in l the highest level the node reads.
	highest := func(r Rect) {
		o.columns(r, func(_ int, c *column) bool {
			if x := cols[c]; x != nil {
				if lo, hi := within(x, c, r); lo < hi {
					l = max(l, x.values.max(lo, hi))
				}
			}
			return true
		})
	}
	for root := range int32(len(members)) {
		if state[root] != unseen {
			continue
		}
		state[root] = open
		setValue(root, cyclic)
		stack = append(stack[:0], frame{id: root})
		for len(stack) > 0 {
			f = &stack[len(stack)-1]
			v := f.id
			child, read = -1, 0
			reads(members[v], next)
			if child >= 0 {
				state[child] = open
				setValue(child, cyclic)
				stack = append(stack, frame{id: child})
				continue
			}
			l = 0
			reads(members[v], highest)
			if l != cyclic {
				l++
			}
			level[v], state[v] = l, done
			setValue(v, l)
			stack = stack[:len(stack)-1]
		}
	}
	// Level and number in one word each, -1 sorting last as it does unsigned.
	order := make([]uint64, len(members))
	for i, m := range members {
		if level[i] == cyclic {
			level[i] = -1
		}
		order[i] = uint64(uint32(level[i]))<<32 | uint64(uint32(m))
	}
	slices.Sort(order)
	for i, v := range order {
		level[i], members[i] = int32(v>>32), int32(uint32(v))
	}
	return level
}

// Readers finds, for a cell that changed, the nodes that read it.
type Readers struct {
	// sets are keyed by sheet and, for reads of a single column, the column;
	// reads of several columns are under column 0.
	sets  map[setKey]*readSet
	fired []firing
}

type setKey struct {
	sheet int32
	col   uint16
}

type read struct {
	row1, row2, node int32
	col1, col2       uint16
}

type readSet struct {
	reads []read // by first row
	last  tree   // their last rows
}

type firing struct {
	s *readSet
	i int
}

// NewReaders returns an empty index.
func NewReaders() *Readers { return &Readers{sets: map[setKey]*readSet{}} }

// Add records that the node reads the rectangle. Call Build when all are in.
func (x *Readers) Add(r Rect, node int32) {
	k := setKey{sheet: r.Sheet}
	if r.Col1 == r.Col2 {
		k.col = r.Col1
	}
	s := x.sets[k]
	if s == nil {
		s = &readSet{}
		x.sets[k] = s
	}
	s.reads = append(s.reads, read{r.Row1, r.Row2, node, r.Col1, r.Col2})
}

// Build prepares the index for Take.
func (x *Readers) Build() {
	for _, s := range x.sets {
		slices.SortFunc(s.reads, func(a, b read) int { return cmp.Compare(a.row1, b.row1) })
		// A power of two, so that every node of the tree covers one stretch.
		s.last = newTree(1 << bits.Len(uint(len(s.reads)-1)))
		for i, r := range s.reads {
			s.last.set(i, r.row2)
		}
	}
}

// Take calls visit for every read that holds the cell and has not been taken
// since the last Reset. So a walk over everything that depends on a set of
// cells meets each read once, however many of the cells it holds.
func (x *Readers) Take(sheet, row int32, col uint16, visit func(node int32)) {
	for _, k := range [2]setKey{{sheet, col}, {sheet, 0}} {
		s := x.sets[k]
		if s == nil {
			continue
		}
		end, _ := slices.BinarySearchFunc(s.reads, row+1, func(r read, row int32) int { return cmp.Compare(r.row1, row) })
		x.take(s, 1, 0, s.last.n, end, row, col, visit)
	}
}

// take walks the tree from its node i, which covers size positions from lo,
// into the branches that start before end and reach the row.
func (x *Readers) take(s *readSet, i, lo, size, end int, row int32, col uint16, visit func(int32)) {
	if lo >= end || s.last.v[i] < row {
		return
	}
	if size == 1 {
		if r := s.reads[lo]; r.col1 <= col && col <= r.col2 {
			s.last.set(lo, math.MinInt32)
			x.fired = append(x.fired, firing{s, lo})
			visit(r.node)
		}
		return
	}
	size /= 2
	x.take(s, 2*i, lo, size, end, row, col, visit)
	x.take(s, 2*i+1, lo+size, size, end, row, col, visit)
}

// Reset gives back the reads that were taken.
func (x *Readers) Reset() {
	for _, f := range x.fired {
		f.s.last.set(f.i, f.s.reads[f.i].row2)
	}
	x.fired = x.fired[:0]
}
