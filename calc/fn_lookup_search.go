package calc

import (
	"math"
	"strconv"
	"strings"
	"sync"
)

// The searches shared by the lookup functions. A list to be searched is a row
// or a column of an array or of a range. A range is read cell by cell, never
// copied, and a range that is searched for exact values a second time gets an
// index, so that many lookups over it do not each read it through.

// LookupCache keeps the indexes exact lookups build over ranges. Without one
// they last for a single evaluation. A resolver that hands out the same cache
// to many evaluations lets formulas share them; it must then report changes
// with [LookupCache.Invalidate] or [LookupCache.Reset]. It is safe for
// concurrent use. The zero value is ready to use.
type LookupCache struct {
	mu      sync.Mutex
	entries map[lookupKey]*lookupIndex
	indexed int // the positions all indexes hold
}

// maxIndexed bounds the memory of a cache, in list positions.
const maxIndexed = 1 << 22

// LookupCacher is an optional interface of a [Resolver]: it keeps the lookup
// indexes of a workbook between evaluations.
type LookupCacher interface {
	// LookupCache returns the workbook's cache, or nil for none.
	LookupCache() *LookupCache
}

// Reset drops every index.
func (l *LookupCache) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	clear(l.entries)
	l.indexed = 0
}

// Invalidate drops the indexes over ranges that hold the cell c. Call it when
// the value of a cell changes.
func (l *LookupCache) Invalidate(c Cell) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k := range l.entries {
		if k.area.Contains(c.Row, c.Column) && strings.EqualFold(k.area.Sheet, c.Sheet) {
			l.indexed -= l.entries[k].size
			delete(l.entries, k)
		}
	}
}

// lookupKey names a list: a range of one row or column, or an array.
type lookupKey struct {
	area   Area
	array  *Array
	first  int
	stride int
}

// lookupIndex is what is known of one list. Its fields are guarded by the
// mutex of its cache.
type lookupIndex struct {
	searches  int
	size      int
	positions map[string][]int32 // by valueKey, in list order; never changed
}

// indexFrom is the shortest list worth indexing.
const indexFrom = 64

// lookup returns the index of a list, or nil and whether it is time to build
// one: from the second search on.
func (l *LookupCache) lookup(k lookupKey) (positions map[string][]int32, build bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	x := l.entries[k]
	if x == nil {
		if l.entries == nil {
			l.entries = map[lookupKey]*lookupIndex{}
		}
		x = &lookupIndex{}
		l.entries[k] = x
	}
	x.searches++
	return x.positions, x.searches > 1
}

// store keeps an index of size positions, making room by dropping the others
// when the cache is full.
func (l *LookupCache) store(k lookupKey, positions map[string][]int32, size int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if size > maxIndexed {
		return
	}
	if l.indexed+size > maxIndexed {
		clear(l.entries)
		l.indexed = 0
	}
	if old := l.entries[k]; old != nil {
		l.indexed -= old.size
	}
	if l.entries == nil {
		l.entries = map[lookupKey]*lookupIndex{}
	}
	l.entries[k] = &lookupIndex{searches: 2, size: size, positions: positions}
	l.indexed += size
}

// valueKey groups values so that any two that compare equal have the same
// key.
func valueKey(v Value) string {
	switch v.kind {
	case KindNumber:
		return "n" + strconv.FormatFloat(v.num+0, 'e', 14, 64)
	case KindBool:
		if v.num != 0 {
			return "b1"
		}
		return "b0"
	case KindText:
		var b strings.Builder
		b.WriteByte('t')
		t := sortReader{s: v.str}
		for {
			r, _, more := t.next()
			if !more {
				return b.String()
			}
			b.WriteRune(rune(sortKey(r) & math.MaxInt32))
		}
	}
	return ""
}

func sameKindEqual(v, want Value) bool { return v.kind == want.kind && Compare(v, want) == 0 }

// lookList is a row or column to be searched.
type lookList struct {
	c *Call
	// An array or a single value: data[first+i*stride].
	data          []Value
	array         *Array
	first, stride int
	// A range of one row or column.
	res      Resolver
	area     Area
	vertical bool
	n        int
}

// block is the source of a lookup: an array, a range or a single value.
type block struct {
	array      *Array
	res        Resolver
	area       Area
	rows, cols int
}

// block reads an argument as a table without copying a range.
func (c *Call) block(v Value) (block, ErrorCode) {
	switch v.kind {
	case KindError:
		return block{}, v.code
	case KindReference:
		areas := v.Areas()
		if len(areas) != 1 {
			return block{}, ErrorValueError
		}
		a := areas[0]
		r, ok := c.resolverFor(a)
		if !ok {
			return block{}, ErrorRef
		}
		if c.e.observer != nil {
			c.e.observer.Read(c.at, a)
		}
		return block{res: r, area: a, rows: a.Rows(), cols: a.Columns()}, 0
	case KindArray:
		a := v.Array()
		return block{array: a, rows: a.rows, cols: a.cols}, 0
	}
	return block{array: ArrayOf(1, v), rows: 1, cols: 1}, 0
}

// at returns the value at row r and column k, counted from 0.
func (b block) at(c *Call, r, k int) Value {
	c.Step(1)
	if b.array != nil {
		return b.array.data[r*b.cols+k]
	}
	return b.res.Cell(Cell{Sheet: b.area.Sheet, Row: b.area.Row1 + r, Column: b.area.Column1 + k})
}

// column returns column k of the block as a list.
func (b block) column(c *Call, k int) lookList {
	l := lookList{c: c, n: b.rows, vertical: true}
	if b.array != nil {
		l.data, l.array, l.first, l.stride = b.array.data, b.array, k, b.cols
		return l
	}
	l.res, l.area = b.res, b.area
	l.area.Column1 += k
	l.area.Column2 = l.area.Column1
	return l
}

// row returns row r of the block as a list.
func (b block) row(c *Call, r int) lookList {
	l := lookList{c: c, n: b.cols}
	if b.array != nil {
		l.data, l.array, l.first, l.stride = b.array.data, b.array, r*b.cols, 1
		return l
	}
	l.res, l.area = b.res, b.area
	l.area.Row1 += r
	l.area.Row2 = l.area.Row1
	return l
}

// list returns the only row or column of the block; ok is false when it has
// more than one of each.
func (b block) list(c *Call) (lookList, bool) {
	switch {
	case b.cols == 1:
		return b.column(c, 0), true
	case b.rows == 1:
		return b.row(c, 0), true
	}
	return lookList{}, false
}

func (l *lookList) at(i int) Value {
	l.c.Step(1)
	if l.data != nil {
		return l.data[l.first+i*l.stride]
	}
	if l.vertical {
		return l.res.Cell(Cell{Sheet: l.area.Sheet, Row: l.area.Row1 + i, Column: l.area.Column1})
	}
	return l.res.Cell(Cell{Sheet: l.area.Sheet, Row: l.area.Row1, Column: l.area.Column1 + i})
}

// each visits the values from first to last until visit returns false. Blank
// cells of a range are passed over.
func (l *lookList) each(visit func(i int, v Value) bool) {
	if l.data != nil {
		for i := range l.n {
			l.c.Step(1)
			if !visit(i, l.data[l.first+i*l.stride]) {
				return
			}
		}
		return
	}
	l.c.scan(l.area, func(row, col int, v Value) bool {
		if l.vertical {
			return visit(row-l.area.Row1, v)
		}
		return visit(col-l.area.Column1, v)
	})
}

// used is the length of the list without the blank end a whole column has:
// a search by halving must not wade through it.
func (l *lookList) used() int {
	if l.data != nil {
		return l.n
	}
	whole := l.vertical && l.n == MaxRows || !l.vertical && l.n == MaxColumns
	if e := l.c.e.extent; e != nil && l.area.Book == "" && l.n > indexFrom {
		rows, cols := e.Extent(l.area.Sheet)
		if l.vertical {
			return max(min(l.n, rows-l.area.Row1+1), 0)
		}
		return max(min(l.n, cols-l.area.Column1+1), 0)
	}
	if !whole {
		return l.n
	}
	last := -1
	l.each(func(i int, _ Value) bool { last = i; return true })
	return last + 1
}

// cache returns the indexes this evaluation may use.
func (l *lookList) cache() *LookupCache {
	c := l.c
	// Arrays live only as long as the evaluation, and so do their indexes.
	if l.data == nil {
		if r, ok := c.e.res.(LookupCacher); ok {
			if cache := r.LookupCache(); cache != nil {
				return cache
			}
		}
	}
	if c.lookups == nil {
		c.lookups = &LookupCache{}
	}
	return c.lookups
}

// indexed returns the positions that may hold want, when the list has an
// index. The first search of a list reads it through; the second builds one.
func (l *lookList) indexed(want Value) ([]int32, bool) {
	if l.n < indexFrom {
		return nil, false
	}
	k := lookupKey{area: l.area, array: l.array, first: l.first, stride: l.stride}
	cache := l.cache()
	positions, build := cache.lookup(k)
	if positions == nil {
		if !build {
			return nil, false
		}
		// No lock is held while reading: the resolver may come back here.
		positions = map[string][]int32{}
		size := 0
		l.each(func(i int, v Value) bool {
			if key := valueKey(v); key != "" {
				positions[key] = append(positions[key], int32(i))
				size++
			}
			return true
		})
		// A scan cut short by a limit has ended the evaluation by now, so
		// only a complete index is kept.
		cache.store(k, positions, size)
	}
	return positions[valueKey(want)], true
}

// exact returns the position of the first value equal to want, or of the last
// one when reverse, and -1 when there is none.
func (l *lookList) exact(want Value, reverse bool) int {
	if positions, ok := l.indexed(want); ok {
		for i := range positions {
			p := positions[i]
			if reverse {
				p = positions[len(positions)-1-i]
			}
			if sameKindEqual(l.at(int(p)), want) {
				return int(p)
			}
		}
		return -1
	}
	found := -1
	l.each(func(i int, v Value) bool {
		if sameKindEqual(v, want) {
			found = i
			return reverse
		}
		return true
	})
	return found
}

// matching returns the position of the first (or last) text the test accepts.
func (l *lookList) matching(accept func(string) bool, reverse bool) int {
	found := -1
	l.each(func(i int, v Value) bool {
		if v.kind == KindText && accept(v.str) {
			found = i
			return reverse
		}
		return true
	})
	return found
}

func hasWildcard(v Value) bool { return v.kind == KindText && strings.ContainsAny(v.str, "*?~") }

// find is the exact search of MATCH, VLOOKUP and HLOOKUP, which read
// wildcards in text.
func (l *lookList) find(want Value) int {
	if hasWildcard(want) {
		w := compileWildcard(want.str)
		return l.matching(func(s string) bool { return w.match(l.c, s) }, false)
	}
	return l.exact(want, false)
}

// ascending is the approximate search of MATCH, VLOOKUP and LOOKUP: the last
// value not above want in a list taken to be ascending, found by halving. An
// equal value met by a probe ends the search at the last of its run.
func (l *lookList) ascending(want Value) int {
	n := l.used()
	found := -1
	lo, hi := 0, n-1
	for lo <= hi {
		mid := int(uint(lo+hi) >> 1)
		// Values of another type are stepped over towards the end.
		i, v := mid, l.at(mid)
		for v.kind != want.kind && i < hi {
			i++
			v = l.at(i)
		}
		if v.kind != want.kind {
			hi = mid - 1
			continue
		}
		switch order := Compare(v, want); {
		case order == 0:
			for i+1 < n && sameKindEqual(l.at(i+1), want) {
				i++
			}
			return i
		case order < 0:
			found, lo = i, mid+1
		default:
			hi = mid - 1
		}
	}
	return found
}

// descending reads a list taken to be descending from the start, up to the
// first value smaller than the one wanted.
func (l *lookList) descending(want Value) int {
	found := -1
	l.each(func(i int, v Value) bool {
		if v.kind != want.kind {
			return true
		}
		order := Compare(v, want)
		if order < 0 {
			return false
		}
		found = i
		return order != 0
	})
	return found
}

// binary is the binary search of XMATCH and XLOOKUP, over values of every
// type at once. Of equal values it finds the first in an ascending list and
// the last in a descending one; mode -1 takes the next smaller value when
// none is equal and mode 1 the next larger. An empty needle ranks above
// every value.
func (l *lookList) binary(want Value, mode int, descending bool) int {
	n := l.used()
	found := -1
	lo, hi := 0, n-1
	for lo <= hi {
		mid := int(uint(lo+hi) >> 1)
		order := rankAgainst(l.at(mid), want)
		if descending {
			order = -order
		}
		if order == 0 {
			found = mid
		}
		if order < 0 || descending && order == 0 {
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if found >= 0 {
		return found
	}
	// lo-1 and lo are the neighbours of the place of want.
	at := -1
	switch {
	case mode == -1 && !descending, mode == 1 && descending:
		at = lo - 1
	case mode != 0:
		at = lo
	}
	if at >= n {
		return -1
	}
	return at
}

// rankAgainst compares a value of a list with the one searched for.
func rankAgainst(v, want Value) int {
	if want.kind == KindBlank {
		return -1
	}
	return Compare(v, want)
}

// nearest is the linear search of XMATCH and XLOOKUP for an equal value or,
// failing that, the closest one below (mode -1) or above (mode 1). Among
// equally good values the first in search order wins.
func (l *lookList) nearest(want Value, mode int, reverse bool) int {
	exact, best := -1, -1
	var bestValue Value
	l.each(func(i int, v Value) bool {
		if v.kind == KindBlank {
			return true
		}
		if sameKindEqual(v, want) {
			exact = i
			return reverse
		}
		order := rankAgainst(v, want)
		if order*mode <= 0 {
			return true
		}
		if best >= 0 {
			closer := Compare(v, bestValue) * mode
			if closer > 0 || closer == 0 && !reverse {
				return true
			}
		}
		best, bestValue = i, v
		return true
	})
	if exact >= 0 {
		return exact
	}
	return best
}
