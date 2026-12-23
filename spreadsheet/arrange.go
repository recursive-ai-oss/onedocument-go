package spreadsheet

import (
	"cmp"
	"encoding/binary"
	"slices"
	"sort"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// Repetition says which pass of a repeated block a stretch belongs to. Block
// is any number that tells the blocks of one arrangement apart, and Index
// counts the passes.
type Repetition struct{ Block, Index int }

// Stretch is a run of rows or columns of an arrangement: Count of them,
// copied from those that start at From, or blank ones when From is 0. Copy
// lists the repetitions the run belongs to, outermost first.
type Stretch struct {
	From, Count int
	Copy        []Repetition
}

// ArrangeRows replaces the rows 1 to through with those the layout lists, in
// its order: a row may be listed any number of times, and one that is not
// listed is removed. The rows below through follow. It is how a band of rows
// is repeated for a list of items.
//
// Cells keep their values, styles and formulas, and rows their settings.
// References follow as they do when Excel inserts rows: a formula in a
// repeated run that refers into the same repetition refers to its own copy;
// from outside, a reference to a single cell goes to the first copy and a
// range grows to cover every copy; what refers only to removed rows becomes
// #REF!. Merged ranges, array formulas and comments that lie within one copy
// are repeated with it, and other ranges stretch. Tables, names, rules,
// validations, links, charts, drawings and pivot sources follow. A table left
// without a row of data is given a blank one.
//
// It returns the row each stretch of the layout starts at, which differs from
// the sum of the counts before it only where such a blank row was added.
func (s *Sheet) ArrangeRows(through int, layout []Stretch) ([]int, error) {
	return s.arrange(true, through, layout)
}

// ArrangeColumns is [Sheet.ArrangeRows] for columns. A table column that is
// repeated gets a name of its own.
func (s *Sheet) ArrangeColumns(through int, layout []Stretch) ([]int, error) {
	return s.arrange(false, through, layout)
}

// placed is a piece of the source in its place in the result.
type placed struct {
	at, atom int
	copy     []Repetition
}

type prefix struct {
	atom int
	copy string
}

// arrangement answers where rows or columns went.
type arrangement struct {
	rows    bool
	through int
	total   int
	// starts cuts the source into atoms, each of which every stretch takes
	// whole or not at all: atom i is [starts[i], starts[i+1]).
	starts []int
	pieces []placed // in the order of the result
	of     [][]int  // the pieces of each atom
	best   map[prefix][2]int
}

func (a *arrangement) limit() int {
	if a.rows {
		return MaxRows
	}
	return MaxColumns
}

func (a *arrangement) size(atom int) int { return a.starts[atom+1] - a.starts[atom] }

func (a *arrangement) atom(n int) int { return sort.SearchInts(a.starts, n+1) - 1 }

func copyKey(c []Repetition) string {
	b := make([]byte, 0, 4*len(c))
	for _, r := range c {
		b = binary.AppendUvarint(binary.AppendUvarint(b, uint64(r.Block)), uint64(r.Index))
	}
	return string(b)
}

func newArrangement(rows bool, through int, layout []Stretch) (*arrangement, error) {
	a := &arrangement{rows: rows, through: through, best: map[prefix][2]int{}}
	bad := func() (*arrangement, error) {
		return nil, invalid("xlsx.invalid-reference", "the arrangement is not of rows or columns of the sheet")
	}
	if through < 0 || through > a.limit() {
		return bad()
	}
	a.starts = []int{1, through + 1}
	for _, st := range layout {
		if st.Count < 0 || st.From < 0 || st.Count > a.limit() || st.From > 0 && st.From-1+st.Count > through {
			return bad()
		}
		a.total += st.Count
		if a.total > a.limit() {
			return nil, invalid("xlsx.off-sheet", "cells would be pushed off the sheet")
		}
		if st.From > 0 && st.Count > 0 {
			a.starts = append(a.starts, st.From, st.From+st.Count)
		}
	}
	slices.Sort(a.starts)
	a.starts = slices.Compact(a.starts)
	a.of = make([][]int, len(a.starts)-1)
	at := 1
	for _, st := range layout {
		if st.From == 0 {
			at += st.Count
			continue
		}
		for i := a.atom(st.From); i < len(a.of) && a.starts[i] < st.From+st.Count; i++ {
			if len(a.pieces) >= MaxRows*2 {
				return bad()
			}
			p := placed{at + a.starts[i] - st.From, i, st.Copy}
			a.of[i] = append(a.of[i], len(a.pieces))
			a.pieces = append(a.pieces, p)
			key := copyKey(st.Copy)
			end := 0
			for _, r := range st.Copy {
				end += len(binary.AppendUvarint(binary.AppendUvarint(nil, uint64(r.Block)), uint64(r.Index)))
				k := prefix{i, key[:end]}
				e, ok := a.best[k]
				if !ok {
					e[0] = p.at
				}
				e[1] = p.at
				a.best[k] = e
			}
		}
		at += st.Count
	}
	return a, nil
}

// find returns the first and last places of row or column n, preferring the
// copies that share the most repetitions with from.
func (a *arrangement) find(n int, from []Repetition) (first, last int, ok bool) {
	if n > a.through {
		p := n - a.through + a.total
		return p, p, p <= a.limit()
	}
	i := a.atom(n)
	if i < 0 || len(a.of[i]) == 0 {
		return 0, 0, false
	}
	off := n - a.starts[i]
	if len(from) > 0 {
		key := copyKey(from)
		for k := len(from); k > 0; k-- {
			if e, ok := a.best[prefix{i, key[:len(copyKey(from[:k]))]}]; ok {
				return e[0] + off, e[1] + off, true
			}
		}
	}
	return a.pieces[a.of[i][0]].at + off, a.pieces[a.of[i][len(a.of[i])-1]].at + off, true
}

// span moves the ends of a stretch, as seen from a cell in the copy from. It
// reports false when nothing of it is left.
func (a *arrangement) span(lo, hi int, from []Repetition) (int, int, bool) {
	// Whole rows and columns stay whole.
	if lo == 1 && hi == a.limit() {
		return lo, hi, true
	}
	n := lo
	for n <= min(hi, a.through) && len(a.of[a.atom(n)]) == 0 {
		n = a.starts[a.atom(n)+1]
	}
	if n > hi {
		return 0, 0, false
	}
	first, _, ok := a.find(n, from)
	if !ok {
		return 0, 0, false
	}
	m := hi
	for m >= n && m <= a.through && len(a.of[a.atom(m)]) == 0 {
		m = a.starts[a.atom(m)] - 1
	}
	_, last, ok := a.find(m, from)
	if !ok {
		last = a.limit()
	}
	if first > last {
		first, last = last, first
	}
	return first, last, true
}

// copies returns where the copies of lo to hi start, when each is whole: every
// place of lo is followed by the rest in the same repetition.
func (a *arrangement) copies(lo, hi int) ([]int, bool) {
	if lo < 1 || hi > a.through || lo > hi {
		return nil, false
	}
	first, last := a.atom(lo), a.atom(hi)
	if len(a.of[first]) == 0 || len(a.of[first]) != len(a.of[last]) {
		return nil, false
	}
	out := make([]int, 0, len(a.of[first]))
	for _, j := range a.of[first] {
		p := a.pieces[j]
		at := p.at + lo - a.starts[first]
		for i := first + 1; i <= last; i++ {
			want := at + a.starts[i] - lo
			k, ok := slices.BinarySearchFunc(a.of[i], want, func(j, want int) int { return cmp.Compare(a.pieces[j].at, want) })
			if !ok || !slices.Equal(a.pieces[a.of[i][k]].copy, p.copy) {
				return nil, false
			}
		}
		out = append(out, at)
	}
	return out, true
}

// all returns every place of row or column n.
func (a *arrangement) all(n int) []int {
	if n > a.through {
		if p, _, ok := a.find(n, nil); ok {
			return []int{p}
		}
		return nil
	}
	list, _ := a.copies(n, n)
	return list
}

func (a *arrangement) coords(g Range) (int, int) {
	if a.rows {
		return g.From.Row, g.To.Row
	}
	return g.From.Column, g.To.Column
}

func (a *arrangement) with(g Range, lo, hi int) Range {
	if a.rows {
		g.From.Row, g.To.Row = lo, hi
	} else {
		g.From.Column, g.To.Column = lo, hi
	}
	return g
}

func (a *arrangement) apply(g Range) (Range, bool) {
	lo, hi := a.coords(g)
	lo, hi, ok := a.span(lo, hi, nil)
	return a.with(g, lo, hi), ok
}

// repeat returns the ranges a merged or array range becomes: one for each
// whole copy, or else the stretched one.
func (a *arrangement) repeat(g Range) []Range {
	lo, hi := a.coords(g)
	if starts, ok := a.copies(lo, hi); ok {
		out := make([]Range, len(starts))
		for i, at := range starts {
			out[i] = a.with(g, at, at+hi-lo)
		}
		return out
	}
	if g, ok := a.apply(g); ok {
		return []Range{g}
	}
	return nil
}

func (a *arrangement) list(s string) string {
	var out []Range
	for _, g := range parseList(s) {
		if g, ok := a.apply(g); ok {
			out = append(out, g)
		}
	}
	return formatList(out)
}

// along returns the row or column of a cell that the arrangement moves.
func (a *arrangement) along(r Ref) int {
	if a.rows {
		return r.Row
	}
	return r.Column
}

func (a *arrangement) move(r Ref, to int) Ref {
	if a.rows {
		r.Row = to
	} else {
		r.Column = to
	}
	return r
}

// edit is the arrangement as a change to the references of formulas, seen from
// a cell in the copy from.
func (a *arrangement) edit(sheet string, from []Repetition) calc.Edit {
	to := func(lo, hi int, cell bool) (int, int, bool) {
		if cell {
			first, _, ok := a.find(lo, from)
			return first, first, ok
		}
		return a.span(lo, hi, from)
	}
	if a.rows {
		return calc.RemapRows{Sheet: sheet, Map: to}
	}
	return calc.RemapColumns{Sheet: sheet, Map: to}
}

func (s *Sheet) arrange(rows bool, through int, layout []Stretch) ([]int, error) {
	if err := s.Load(); err != nil {
		return nil, err
	}
	a, err := newArrangement(rows, through, layout)
	if err != nil {
		return nil, err
	}
	starts := make([]int, len(layout))
	at := 1
	for i, st := range layout {
		starts[i] = at
		at += st.Count
	}
	if with, blanks := s.keepTableRows(a, layout); len(blanks) > 0 {
		for _, blank := range blanks {
			for i := range starts {
				if starts[i] >= blank {
					starts[i]++
				}
			}
		}
		if a, err = newArrangement(rows, through, with); err != nil {
			return nil, err
		}
	}
	if g, ok := s.data.bounds(); ok {
		if last := a.along(g.To); last > through && last-through+a.total > a.limit() {
			return nil, invalid("xlsx.off-sheet", "cells would be pushed off the sheet")
		}
	}
	arrays := s.data.arrays
	for _, g := range arrays {
		for _, to := range a.repeat(g) {
			if to.To.Row-to.From.Row != g.To.Row-g.From.Row || to.To.Column-to.From.Column != g.To.Column-g.From.Column {
				return nil, invalid("xlsx.part-of-array", "the array formula in "+g.From.String()+" cannot be split")
			}
		}
	}
	w := s.wb
	sheets := w.loadAll()
	// Shared formulas that are moved, or refer elsewhere, are written out.
	formulas := false
	apart := map[*Sheet]map[int32]bool{}
	for _, o := range sheets {
		formulas = formulas || len(o.data.formulas) > 0
		groups := map[int32]bool{}
		for si, an := range o.anchors {
			if o == s || strings.ContainsAny(an.text, "![") {
				groups[si] = true
			}
		}
		if _, err := o.split(groups); err != nil {
			return nil, err
		}
		apart[o] = groups
	}
	for _, o := range sheets {
		if len(apart[o]) > 0 {
			if err := o.unshare(apart[o]); err != nil {
				return nil, err
			}
			o.changed()
		}
	}
	s.rebaseArranged(a)
	headers := s.arrangeTables(a)
	s.arrangeCells(a)
	outside := a.edit(s.name, nil)
	copies := map[string]calc.Edit{}
	for _, o := range sheets {
		o.rewriteCells(o == s, func(text, host string, at Ref) (string, bool) {
			e := outside
			if o == s {
				// The copy the cell is in: the last piece that starts at or
				// before it.
				n := a.along(at)
				i, found := slices.BinarySearchFunc(a.pieces, n, func(p placed, n int) int { return cmp.Compare(p.at, n) })
				if !found {
					i--
				}
				if i >= 0 && n < a.pieces[i].at+a.size(a.pieces[i].atom) {
					from := a.pieces[i].copy
					key := copyKey(from)
					if e = copies[key]; e == nil {
						e = a.edit(s.name, from)
						copies[key] = e
					}
				}
			}
			return adjustFormula(text, host, e)
		})
	}
	w.rewriteOutsideCells(sheets, func(text, host string, _ Ref) (string, bool) {
		return adjustFormula(text, host, outside)
	})
	for _, h := range headers {
		if err := (Cell{s: s, ref: h.at}).SetString(h.name); err != nil {
			return nil, err
		}
	}
	s.arrangeRanges(a)
	s.arrangeNotes(a)
	s.arrangeDrawings(a)
	s.arrangePivots(a)
	s.changed()
	if formulas {
		// What the formulas gave before is for other cells.
		s.dropCachedValues()
		w.dropCalcChain()
		w.recalculateOnOpen()
	}
	w.stale()
	return starts, nil
}

func (s *Sheet) dropCachedValues() {
	for i := range s.data.rows {
		r := &s.data.rows[i]
		for j, id := range r.formulas {
			if id != 0 {
				r.cells[j].kind, r.cells[j].bits = kEmpty, 0
			}
		}
	}
}

// keepTableRows adds a blank row below the header of each table that would be
// left without data.
func (s *Sheet) keepTableRows(a *arrangement, layout []Stretch) ([]Stretch, []int) {
	if !a.rows {
		return layout, nil
	}
	var blanks []int // where each was added, in the order added
	for _, t := range s.Tables() {
		g := t.Range()
		if t.HeaderRows() == 0 {
			continue
		}
		head, _, ok := a.find(g.From.Row, nil)
		if !ok {
			continue
		}
		data := false
		for n := g.From.Row + 1; n <= g.To.Row-t.TotalsRows() && !data; n++ {
			_, _, data = a.find(n, nil)
		}
		if data {
			continue
		}
		// Cut the layout after the header row.
		at := 1
		var out []Stretch
		for i, st := range layout {
			if k := head - at + 1; k > 0 && k <= st.Count {
				out = append(out, Stretch{st.From, k, st.Copy}, Stretch{0, 1, st.Copy})
				if k < st.Count {
					rest := Stretch{Count: st.Count - k, Copy: st.Copy}
					if st.From > 0 {
						rest.From = st.From + k
					}
					out = append(out, rest)
				}
				layout = append(out, layout[i+1:]...)
				blanks = append(blanks, head+1)
				break
			}
			out = append(out, st)
			at += st.Count
		}
	}
	return layout, blanks
}

// arrangeCells moves the cells and the settings of rows or columns.
func (s *Sheet) arrangeCells(a *arrangement) {
	d := &s.data
	old := d.rows
	arrays := d.arrays
	if a.rows {
		var out []row
		used := map[int32]bool{}
		from := func(n int) int {
			i, _ := slices.BinarySearchFunc(old, n, func(r row, n int) int { return cmp.Compare(int(r.num), n) })
			return i
		}
		for _, p := range a.pieces {
			lo, hi := a.starts[p.atom], a.starts[p.atom+1]
			for i := from(lo); i < len(old) && int(old[i].num) < hi; i++ {
				r := row{num: int32(p.at + int(old[i].num) - lo), cells: slices.Clone(old[i].cells),
					formulas: slices.Clone(old[i].formulas)}
				if e := old[i].ext; e != nil {
					c := *e
					c.cells = cloneExtras(e.cells)
					// Unread content between rows stays in one place.
					if used[old[i].num] {
						c.before = ""
					}
					r.ext = &c
				}
				used[old[i].num] = true
				out = append(out, r)
			}
		}
		for i := from(a.through + 1); i < len(old); i++ {
			r := old[i]
			r.num += int32(a.total - a.through)
			out = append(out, r)
		}
		for i := range from(a.through + 1) {
			if e := old[i].ext; e != nil && !used[old[i].num] {
				d.tail = e.before + d.tail
			}
		}
		d.rows = out
	} else {
		for i := range old {
			r := &old[i]
			out := row{num: r.num}
			var extras map[uint16]cellExtra
			put := func(j, col int) {
				c := r.cells[j]
				if r.ext != nil {
					if x, ok := r.ext.cells[c.col]; ok {
						if extras == nil {
							extras = map[uint16]cellExtra{}
						}
						extras[uint16(col)] = x
					}
				}
				c.col = uint16(col)
				out.cells = append(out.cells, c)
				if r.formulas != nil {
					out.formulas = append(out.formulas, r.formulas[j])
				}
			}
			for _, p := range a.pieces {
				lo, hi := a.starts[p.atom], a.starts[p.atom+1]
				for j, _ := r.find(lo); j < len(r.cells) && int(r.cells[j].col) < hi; j++ {
					put(j, p.at+int(r.cells[j].col)-lo)
				}
			}
			for j, _ := r.find(a.through + 1); j < len(r.cells); j++ {
				put(j, int(r.cells[j].col)+a.total-a.through)
			}
			if r.ext != nil {
				e := *r.ext
				e.cells = extras
				out.ext = &e
			}
			*r = out
		}
		s.arrangeColumnRuns(a)
	}
	d.count = 0
	for i := range d.rows {
		d.count += len(d.rows[i].cells)
	}
	// Array formulas carry their range.
	d.arrays = nil
	for _, g := range arrays {
		for _, to := range a.repeat(g) {
			d.arrays = append(d.arrays, to)
			if r := d.row(to.From.Row); r != nil {
				if j, ok := r.find(to.From.Column); ok {
					if id := r.formulaAt(j); id != 0 {
						f := d.formula(id)
						f.ref = to.stored()
						r.setFormula(j, d.intern(f))
					}
				}
			}
		}
	}
}

func cloneExtras(m map[uint16]cellExtra) map[uint16]cellExtra {
	if m == nil {
		return nil
	}
	out := make(map[uint16]cellExtra, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func (s *Sheet) arrangeColumnRuns(a *arrangement) {
	var cols []colRun
	add := func(c colRun, lo, hi, at int) {
		from, to := max(c.min, lo), min(c.max, hi-1)
		if from > to || at+from-lo > MaxColumns {
			return
		}
		n := c
		n.min, n.max = at+from-lo, min(at+to-lo, MaxColumns)
		cols = append(cols, n)
	}
	for _, p := range a.pieces {
		for _, c := range s.cols {
			add(c, a.starts[p.atom], a.starts[p.atom+1], p.at)
		}
	}
	for _, c := range s.cols {
		add(c, a.through+1, MaxColumns+1, a.total+1)
	}
	slices.SortStableFunc(cols, func(x, y colRun) int { return cmp.Compare(x.min, y.min) })
	s.cols = cols
	s.writeColumns()
}

// rebaseArranged writes the relative references of a rule whose first cell is
// removed for the first one that stays.
func (s *Sheet) rebaseArranged(a *arrangement) {
	for _, r := range s.rules() {
		list := r.ranges()
		if len(list) == 0 {
			continue
		}
		anchor := list[0].From
		if _, _, ok := a.find(a.along(anchor), nil); ok {
			continue
		}
		for _, g := range list {
			lo, hi := a.coords(g)
			n := lo
			for n <= hi {
				if _, _, ok := a.find(n, nil); ok {
					break
				}
				n++
			}
			if n <= hi {
				first := a.move(g.From, n)
				r.formulas(func(_ int, text string) string { return ruleText(text, anchor, first) })
				s.changed()
				break
			}
		}
	}
}

func (s *Sheet) arrangeRanges(a *arrangement) {
	root := s.frame.Root()
	var all []markup.Node
	for n := range root.Descendants() {
		all = append(all, n)
	}
	var gone []markup.Node
	for _, n := range all {
		switch name := n.LocalName(); {
		case n.Is(nsMain, "mergeCell"):
			g, err := ParseRange(attr(n, "ref"))
			if err != nil {
				continue
			}
			list := slices.DeleteFunc(a.repeat(g), func(g Range) bool { return g.From == g.To })
			if len(list) == 0 {
				gone = append(gone, n)
				continue
			}
			parent := n.Parent()
			for _, g := range list[:len(list)-1] {
				n.InsertXMLBefore(el("mergeCell", "ref", g.stored()).xml(n.Prefix()))
			}
			setAttr(n, "ref", list[len(list)-1].stored())
			if parent.LocalName() == "mergeCells" {
				count := 0
				for range parent.Elements() {
					count++
				}
				setAttr(parent, "count", itoa(count))
			}
		case n.Is(nsMain, "hyperlink"), n.Is(nsMain, "autoFilter"), n.Is(nsMain, "sortState"), n.Is(nsMain, "sortCondition"):
			g, err := ParseRange(attr(n, "ref"))
			if err != nil {
				continue
			}
			moved, ok := a.apply(g)
			if !ok {
				gone = append(gone, n)
				continue
			}
			setAttr(n, "ref", moved.stored())
			if name == "autoFilter" && !a.rows && moved.To.Column-moved.From.Column != g.To.Column-g.From.Column {
				// Criteria count columns from the left edge.
				for c := range n.Elements() {
					c.Remove()
				}
			}
		case n.Is(nsMain, "conditionalFormatting"), n.Is(nsMain, "dataValidation") && !n.Parent().Is(nsX14, "dataValidations"),
			n.Is(nsMain, "protectedRange"), n.Is(nsMain, "ignoredError"):
			if list, ok := n.Attr("", "sqref"); ok {
				if list = a.list(list); list == "" {
					gone = append(gone, n)
				} else {
					setAttr(n, "sqref", list)
				}
			}
		case n.Is(nsXM, "sqref"):
			if list := a.list(textOf(n)); list == "" {
				gone = append(gone, n.Parent())
			} else {
				n.SetText(list)
			}
		case n.Is(nsMain, "brk") && n.Parent().Is(nsMain, map[bool]string{true: "rowBreaks", false: "colBreaks"}[a.rows]):
			if at, _, ok := a.find(attrInt(n, "id", 0)+1, nil); ok {
				setAttr(n, "id", itoa(at-1))
			} else {
				gone = append(gone, n)
			}
		}
	}
	for _, n := range gone {
		switch {
		case n.Is(nsMain, "hyperlink"):
			s.removeHyperlink(n)
		case n.Is(nsMain, "autoFilter"), n.Is(nsMain, "sortState"), n.Is(nsMain, "sortCondition"):
			n.Remove()
		default:
			s.removeExtensible(n)
		}
	}
}

// arrangeTables moves the tables and returns the header cells to be written
// for repeated columns, where they are once the cells have moved.
func (s *Sheet) arrangeTables(a *arrangement) []headerCell {
	var headers []headerCell
	for _, t := range slices.Clone(s.Tables()) {
		old := t.Range()
		g, ok := a.apply(old)
		if !ok {
			t.remove()
			continue
		}
		if a.rows {
			g.To.Row = max(g.To.Row, g.From.Row+t.HeaderRows()+t.TotalsRows())
		} else {
			headers = append(headers, t.arrangeColumns(a, old, g)...)
		}
		if g != old {
			t.setRange(g)
		}
	}
	return headers
}

// arrangeColumns lists the columns of a table as they will stand.
func (t *Table) arrangeColumns(a *arrangement, old, g Range) []headerCell {
	nodes := t.columnNodes()
	from := make([]int, g.To.Column-g.From.Column+1) // the old column of each, from 1
	for i := range nodes {
		for _, p := range a.all(old.From.Column + i) {
			if p >= g.From.Column && p <= g.To.Column {
				from[p-g.From.Column] = i + 1
			}
		}
	}
	list := t.x.root().Child(nsMain, "tableColumns")
	source := make([]string, len(nodes))
	names := make([]string, len(nodes))
	used := map[string]bool{}
	next := 1
	for i, c := range nodes {
		source[i], names[i] = string(c.XML()), attr(c, "name")
		used[strings.ToLower(names[i])] = true
		next = max(next, attrInt(c, "id", 0)+1)
	}
	for _, c := range nodes {
		c.Remove()
	}
	var headers []headerCell
	seen := map[int]bool{}
	for k, i := range from {
		fragment := el("tableColumn").num("id", next).set("name", "").xml(list.Prefix())
		if i > 0 {
			fragment = source[i-1]
		}
		node, err := list.AppendXML(fragment)
		if err != nil {
			continue
		}
		if i > 0 && !seen[i] {
			seen[i] = true
			continue
		}
		base := "Column"
		if i > 0 {
			base = names[i-1]
		}
		name := base
		for n := 2; name == "Column" || used[strings.ToLower(name)]; n++ {
			name = base + itoa(n)
		}
		used[strings.ToLower(name)] = true
		setAttr(node, "id", itoa(next))
		next++
		setAttr(node, "name", name)
		if t.HeaderRows() > 0 {
			headers = append(headers, headerCell{Ref{g.From.Row, g.From.Column + k}, decodeText(name)})
		}
	}
	setAttr(list, "count", itoa(len(from)))
	t.x.touch()
	return headers
}

func (s *Sheet) arrangePivots(a *arrangement) {
	for _, part := range s.related(relPivotTable) {
		if x, err := s.wb.xml(part); err == nil {
			loc := x.root().Child(nsMain, "location")
			if g, err := ParseRange(attr(loc, "ref")); err == nil {
				if to, ok := a.apply(g); ok && to != g {
					setAttr(loc, "ref", to.stored())
					x.touch()
				}
			}
		}
	}
	for _, x := range s.wb.partsOfType(ctPivotCache) {
		src := x.root().Child(nsMain, "cacheSource").Child(nsMain, "worksheetSource")
		if !strings.EqualFold(attr(src, "sheet"), s.name) {
			continue
		}
		if g, err := ParseRange(attr(src, "ref")); err == nil {
			if to, ok := a.apply(g); ok {
				setAttr(src, "ref", to.stored())
			}
		}
		// The stored records describe the cells as they were.
		if err := x.root().SetAttr("", "refreshOnLoad", "1"); err != nil {
			s.defect("xlsx.references-not-adjusted", diag.Dropped, err.Error(), Ref{})
		}
		x.touch()
	}
}

// arrangeDrawings moves the cells that pictures, shapes and charts are
// anchored to.
func (s *Sheet) arrangeDrawings(a *arrangement) {
	name := "col"
	if a.rows {
		name = "row"
	}
	for _, part := range s.related(relDrawing) {
		x, err := s.wb.xml(part)
		if err != nil {
			s.defect("xlsx.references-not-adjusted", diag.Dropped, err.Error(), Ref{})
			continue
		}
		// An anchor in removed rows goes to the next one that stays.
		place := func(n int) int {
			lo, _, ok := a.span(n, a.limit()-1, nil)
			if !ok {
				return max(a.total, 1)
			}
			return lo
		}
		for anchor := range everyAnchor(x.root()) {
			from := anchor.Child(nsSD, "from").Child(nsSD, name)
			if from.IsZero() {
				continue
			}
			oldFrom := atoi(textOf(from)) + 1
			newFrom := place(oldFrom)
			from.SetText(itoa(newFrom - 1))
			to := anchor.Child(nsSD, "to").Child(nsSD, name)
			if !to.IsZero() {
				oldTo := atoi(textOf(to)) + 1
				var newTo int
				switch starts, whole := a.copies(oldFrom, oldTo); {
				case attr(anchor, "editAs") == "oneCell" || attr(anchor, "editAs") == "absolute":
					newTo = newFrom + oldTo - oldFrom
				case whole && len(starts) > 0:
					newTo = starts[0] + oldTo - oldFrom
				default:
					_, last, ok := a.find(oldTo, nil)
					if !ok {
						last = place(oldTo)
					}
					newTo = max(last, newFrom)
				}
				to.SetText(itoa(min(newTo, a.limit()) - 1))
			}
			x.touch()
		}
	}
}
