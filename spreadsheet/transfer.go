package spreadsheet

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
)

// CopyRange copies the cells of g to the block of the same size whose top left
// cell is to, on the same sheet or another of the workbook, as copy and paste
// does. Values, formats, formulas, merged cells, conditional formats,
// validations, links and comments are copied, and what the destination held is
// replaced. Relative references in the copied formulas move with them, so a
// reference pushed off the sheet becomes #REF!. The input cells of a copied
// data table, which are relative references too, move in the same way; one
// pushed off the sheet is marked deleted. Whole rows take
// their heights with them and whole columns their widths. A table in the range is copied as
// cells only.
//
// It refuses, changing nothing, to copy part of an array formula or of a
// merged block, or to write over part of one, over a pivot table, or over the
// header or totals row of a table.
func (s *Sheet) CopyRange(g Range, to Cell) error { return s.transfer(g, to, false) }

// MoveRange moves the cells of g to the block whose top left cell is to, as cut
// and paste does. It takes what [Sheet.CopyRange] copies, leaves g empty, and
// takes whole tables with it. Formulas keep referring to the same cells:
// every reference in the workbook into g follows it, in formulas, names,
// rules and charts, and a reference into cells that are written over becomes
// #REF!. A range that only partly lies in g is left as it is. The input cells
// of data tables follow in the same way, and one that is written over is marked
// deleted.
//
// It refuses, changing nothing, what CopyRange refuses, moving part of the
// header of a table, writing over a whole table, taking a data table or an
// input cell of one to another sheet without the other, and putting a data
// table where it has no row above it or no column to its left.
func (s *Sheet) MoveRange(g Range, to Cell) error { return s.transfer(g, to, true) }

// move is one cut or copy of a block of cells.
type transfer struct {
	src, dst   *Sheet
	from, to   Range
	dRow, dCol int
	cut        bool
}

// within reports whether all of a lies in b.
func within(b, a Range) bool {
	return a.From.Row >= b.From.Row && a.To.Row <= b.To.Row && a.From.Column >= b.From.Column && a.To.Column <= b.To.Column
}

func intersect(a, b Range) (Range, bool) {
	g := Range{Ref{max(a.From.Row, b.From.Row), max(a.From.Column, b.From.Column)},
		Ref{min(a.To.Row, b.To.Row), min(a.To.Column, b.To.Column)}}
	return g, g.From.Row <= g.To.Row && g.From.Column <= g.To.Column
}

// subtract returns what is left of each range of list outside cut, as up to
// four ranges: above, below, left and right.
func subtract(list []Range, cut Range) []Range {
	var out []Range
	for _, g := range list {
		i, ok := intersect(g, cut)
		if !ok {
			out = append(out, g)
			continue
		}
		if g.From.Row < i.From.Row {
			out = append(out, Range{g.From, Ref{i.From.Row - 1, g.To.Column}})
		}
		if g.To.Row > i.To.Row {
			out = append(out, Range{Ref{i.To.Row + 1, g.From.Column}, g.To})
		}
		if g.From.Column < i.From.Column {
			out = append(out, Range{Ref{i.From.Row, g.From.Column}, Ref{i.To.Row, i.From.Column - 1}})
		}
		if g.To.Column > i.To.Column {
			out = append(out, Range{Ref{i.From.Row, i.To.Column + 1}, Ref{i.To.Row, g.To.Column}})
		}
	}
	return out
}

func (m *transfer) offset(g Range) Range {
	return Range{Ref{g.From.Row + m.dRow, g.From.Column + m.dCol}, Ref{g.To.Row + m.dRow, g.To.Column + m.dCol}}
}

func (m *transfer) same() bool { return m.src == m.dst }

// leaving reports whether a place on sheet s is emptied by the move.
func (m *transfer) leaving(s *Sheet, at Ref) bool { return m.cut && s == m.src && m.from.Contains(at) }

func (m *transfer) edit() calc.MoveCells {
	e := calc.MoveCells{From: calc.Area{Sheet: m.src.name, Row1: m.from.From.Row, Column1: m.from.From.Column,
		Row2: m.from.To.Row, Column2: m.from.To.Column}, ToRow: m.to.From.Row, ToColumn: m.to.From.Column}
	if !m.same() {
		e.ToSheet = m.dst.name
	}
	return e
}

func (s *Sheet) transfer(g Range, to Cell, cut bool) error {
	if err := s.Load(); err != nil {
		return err
	}
	d := to.s
	if d == nil || d.wb != s.wb {
		return invalid("xlsx.invalid-reference", "the destination is not a cell of this workbook")
	}
	if err := d.Load(); err != nil {
		return err
	}
	if !g.Valid() || !to.ref.Valid() {
		return invalid("xlsx.invalid-range", "not a range")
	}
	m := &transfer{src: s, dst: d, from: g, dRow: to.ref.Row - g.From.Row, dCol: to.ref.Column - g.From.Column, cut: cut}
	m.to = m.offset(g)
	if !m.to.Valid() {
		return invalid("xlsx.off-sheet", "cells would be pushed off the sheet")
	}
	if m.same() && m.to == g {
		return nil
	}
	moving, err := m.check()
	if err != nil {
		return err
	}
	return m.run(moving)
}

// check refuses what cannot be done, before anything is changed, and returns
// the tables that move.
func (m *transfer) check() ([]*Table, error) {
	s, d := m.src, m.dst
	refuse := func(code, msg string) ([]*Table, error) { return nil, invalid(code, msg) }
	for _, a := range s.data.arrays {
		if a.Overlaps(m.from) && !within(m.from, a) {
			return refuse("xlsx.part-of-array", "the array formula in "+a.From.String()+" cannot be split")
		}
	}
	for _, a := range d.data.arrays {
		if a.Overlaps(m.to) && !within(m.to, a) && !(m.cut && m.same() && within(m.from, a)) {
			return refuse("xlsx.part-of-array", "the array formula in "+a.From.String()+" cannot be split")
		}
	}
	for _, g := range s.MergedCells() {
		if g.Overlaps(m.from) && !within(m.from, g) {
			return refuse("xlsx.part-of-merge", "the merged range "+g.String()+" cannot be split")
		}
	}
	for _, g := range d.MergedCells() {
		if g.Overlaps(m.to) && !within(m.to, g) && !(m.cut && m.same() && within(m.from, g)) {
			return refuse("xlsx.part-of-merge", "the merged range "+g.String()+" cannot be split")
		}
	}
	var moving []*Table
	for _, t := range s.Tables() {
		r := t.Range()
		switch {
		case !m.cut:
		case within(m.from, r):
			moving = append(moving, t)
		case t.HeaderRows() > 0 && (Range{r.From, Ref{r.From.Row, r.To.Column}}).Overlaps(m.from),
			t.TotalsRows() > 0 && (Range{Ref{r.To.Row, r.From.Column}, r.To}).Overlaps(m.from):
			return refuse("xlsx.table-rows", "part of the header or totals of the table "+t.Name()+" cannot be moved")
		}
	}
	for _, t := range d.Tables() {
		if slices.Contains(moving, t) {
			continue
		}
		r := t.Range()
		if m.cut && within(m.to, r) {
			return refuse("xlsx.overlap", "the table "+t.Name()+" would be written over")
		}
		if t.HeaderRows() > 0 && (Range{r.From, Ref{r.From.Row, r.To.Column}}).Overlaps(m.to) ||
			t.TotalsRows() > 0 && (Range{Ref{r.To.Row, r.From.Column}, r.To}).Overlaps(m.to) {
			return refuse("xlsx.table-rows", "the header or totals of the table "+t.Name()+" would be written over")
		}
		for _, o := range moving {
			if m.offset(o.Range()).Overlaps(r) {
				return refuse("xlsx.overlap", "the table "+o.Name()+" would overlap the table "+t.Name())
			}
		}
	}
	pivots := func(sheet *Sheet, g Range) error {
		for _, part := range sheet.related(relPivotTable) {
			x, err := sheet.wb.xml(part)
			if err != nil {
				return err
			}
			if at, err := ParseRange(attr(x.root().Child(nsMain, "location"), "ref")); err == nil && at.Overlaps(g) {
				return invalid("xlsx.pivot-table", "a pivot table cannot be moved or written over")
			}
		}
		return nil
	}
	if err := pivots(d, m.to); err != nil {
		return nil, err
	}
	if m.cut {
		if err := pivots(s, m.from); err != nil {
			return nil, err
		}
		if g, ok := s.AutoFilter(); ok && !m.same() && g.Overlaps(m.from) {
			return refuse("xlsx.auto-filter", "a filtered range cannot be moved to another sheet")
		}
	}
	if err := m.checkDataTables(); err != nil {
		return nil, err
	}
	// Notes that go over need a destination whose notes can be read.
	if slices.ContainsFunc(s.Comments(), func(c Comment) bool { return m.from.Contains(c.Ref) }) {
		if _, err := d.comments(); err != nil {
			return nil, err
		}
	}
	return moving, nil
}

// carried is one cell on its way: its place in the destination, what it holds
// and its formula, already as it reads there.
type carried struct {
	at      Ref
	cell    cell
	pooled  pooled
	formula formula
	extra   cellExtra
}

// pooledKind reports whether the bits of a cell index the sheet's own pool.
func pooledKind(kind uint8) bool {
	return kind == kStr || kind == kInline || kind == kError || kind == kDate
}

// inside calls visit for each stored cell of g.
func (s *store) inside(g Range, visit func(r *row, i int)) {
	first, _ := s.find(g.From.Row)
	for k := first; k < len(s.rows) && int(s.rows[k].num) <= g.To.Row; k++ {
		r := &s.rows[k]
		i, _ := r.find(g.From.Column)
		for ; i < len(r.cells) && int(r.cells[i].col) <= g.To.Column; i++ {
			visit(r, i)
		}
	}
}

// ownText returns the text of a cell's formula, which for a cell of a shared
// formula is worked out from the group's.
func (s *Sheet) ownText(f formula, at Ref) (string, error) {
	if f.kind != SharedFormula || f.text != "" {
		return f.text, nil
	}
	a, ok := s.anchors[f.si]
	if ok {
		if text, ok := shiftFormula(a.text, at.Row-a.ref.Row, at.Column-a.ref.Column); ok {
			return text, nil
		}
	}
	return "", diag.NewError(diag.ErrUnsupported, "xlsx.shared-formula-unreadable",
		diag.Location{Sheet: s.name, Cell: at.String()},
		"the shared formula cannot be read, so its cells cannot be given their own")
}

// gather reads the cells of the source block.
func (m *transfer) gather() ([]carried, error) {
	s := m.src
	var out []carried
	var failed error
	move := m.edit()
	s.data.inside(m.from, func(r *row, i int) {
		c := r.cells[i]
		at := Ref{int(r.num), int(c.col)}
		x := carried{at: Ref{at.Row + m.dRow, at.Column + m.dCol}, cell: c}
		if pooledKind(c.kind) {
			x.pooled = s.data.pool[c.bits]
		}
		if r.ext != nil {
			x.extra = r.ext.cells[c.col]
		}
		if id := r.formulaAt(i); id != 0 {
			f := s.data.formula(id)
			text, err := s.ownText(f, at)
			if err != nil {
				failed = err
				return
			}
			if f.kind == SharedFormula {
				f.kind, f.ref, f.si = NormalFormula, "", -1
			}
			if text != "" {
				if parsed, err := calc.Parse(text); err == nil {
					var changed bool
					var g *calc.Formula
					if m.cut {
						g, changed = parsed.Moved(move)
					} else {
						g = parsed.Shift(m.dRow, m.dCol)
						changed = g != parsed
					}
					if changed {
						text = g.Format(calc.Stored())
					}
				} else if !m.cut {
					failed = diag.NewError(diag.ErrUnsupported, "xlsx.formula-unreadable",
						diag.Location{Sheet: s.name, Cell: at.String()}, "a formula that cannot be read cannot be copied")
					return
				}
			}
			f.text = text
			if f.kind == DataTableFormula {
				f.attrs = rewriteInputs(f.attrs, func(in Ref) (Ref, bool) {
					to, ok, _ := m.input(s, true, in)
					return to, ok
				})
			}
			if f.ref != "" {
				if g, err := ParseRange(f.ref); err == nil {
					f.ref = m.offset(g).stored()
				}
			}
			x.formula = f
		}
		out = append(out, x)
	})
	return out, failed
}

// breakGroups gives cells of shared formulas their own formulas where the
// group cannot stay together: a cell of it moves or is written over, or, for a
// move, what it refers to moves.
func (m *transfer) breakGroups(sheets []*Sheet) error {
	move := m.edit()
	apart := map[*Sheet]map[int32]bool{}
	for _, o := range sheets {
		if len(o.anchors) == 0 {
			continue
		}
		groups := map[int32]bool{}
		for i := range o.data.rows {
			r := &o.data.rows[i]
			for j, id := range r.formulas {
				if id == 0 {
					continue
				}
				f := o.data.formula(id)
				if f.kind != SharedFormula || groups[f.si] {
					continue
				}
				at := Ref{int(r.num), int(r.cells[j].col)}
				if o == m.dst && m.to.Contains(at) || m.leaving(o, at) {
					groups[f.si] = true
					continue
				}
				if !m.cut {
					continue
				}
				text, err := o.ownText(f, at)
				if err != nil {
					// It is left as it is.
					continue
				}
				if _, changed := adjustFormula(text, o.name, move); changed {
					groups[f.si] = true
				}
			}
		}
		if _, err := o.split(groups); err != nil {
			return err
		}
		apart[o] = groups
	}
	for o, groups := range apart {
		if len(groups) > 0 {
			if err := o.unshare(groups); err != nil {
				return err
			}
			o.changed()
		}
	}
	return nil
}

func (m *transfer) run(moving []*Table) error {
	s, d, w := m.src, m.dst, m.src.wb
	sheets := []*Sheet{s}
	if !m.same() {
		sheets = append(sheets, d)
	}
	if m.cut {
		sheets = w.loadAll()
	}
	// What can still fail is worked out before anything changes.
	cells, err := m.gather()
	if err != nil {
		return err
	}
	rules, err := m.gatherRules()
	if err != nil {
		return err
	}
	if err := m.breakGroups(sheets); err != nil {
		return err
	}
	links := m.gatherLinks()
	notes := m.gatherNotes()
	// Style and settings of the rows and columns, read before they change.
	styles := m.gapStyles(cells)
	heights, widths := m.gatherSizes()

	// The array formulas of the block go along, those written over are gone.
	var arrays []Range
	for _, g := range s.data.arrays {
		if within(m.from, g) {
			arrays = append(arrays, m.offset(g))
		}
	}
	if m.cut {
		s.data.arrays = slices.DeleteFunc(s.data.arrays, func(g Range) bool { return within(m.from, g) })
	}
	d.data.arrays = slices.DeleteFunc(d.data.arrays, func(g Range) bool { return m.to.Contains(g.From) })

	clearBlock := func(o *Sheet, g Range) {
		var gone []Ref
		o.data.inside(g, func(r *row, i int) { gone = append(gone, Ref{int(r.num), int(r.cells[i].col)}) })
		for _, at := range gone {
			o.data.remove(at)
		}
	}
	if m.cut {
		// Tables leave first, so that their formulas are rewritten as ones
		// that move and not as ones that stay.
		m.liftTables(moving)
		m.followInputs()
		clearBlock(s, m.from)
	}
	clearBlock(d, m.to)
	if m.cut {
		edit := m.edit()
		w.rewriteFormulas(sheets, false, func(text, host string, _ Ref) (string, bool) {
			return adjustFormula(text, host, edit)
		})
	}

	for _, c := range cells {
		r, i := d.data.make(c.at, 0)
		bits := c.cell.bits
		if pooledKind(c.cell.kind) {
			bits = d.data.addString(c.pooled)
		}
		r.cells[i] = c.cell
		r.cells[i].col, r.cells[i].bits = uint16(c.at.Column), bits
		id := uint32(0)
		if c.formula != (formula{}) {
			id = d.data.intern(c.formula)
		}
		r.setFormula(i, id)
		if c.extra != (cellExtra{}) {
			e := r.extra()
			if e.cells == nil {
				e.cells = map[uint16]cellExtra{}
			}
			e.cells[uint16(c.at.Column)] = c.extra
		}
	}
	for at, style := range styles {
		r, i := d.data.make(at, style)
		r.cells[i].style = style
	}
	d.data.arrays = append(d.data.arrays, arrays...)
	m.putSizes(heights, widths)

	m.moveMerges()
	if err := m.putRules(rules); err != nil {
		return err
	}
	if err := m.putLinks(links); err != nil {
		return err
	}
	if err := m.putNotes(notes); err != nil {
		return err
	}
	if m.cut {
		if err := m.landTables(moving); err != nil {
			return err
		}
		m.moveOthers()
	}
	s.changed()
	d.changed()
	w.stale()
	for _, o := range sheets {
		if len(o.data.formulas) > 0 {
			w.dropCalcChain()
			w.recalculateOnOpen()
			break
		}
	}
	return nil
}

// gapStyles returns the styled empty cells the destination needs: where the
// source has no cell but its row or column gives a format that the
// destination's would not.
func (m *transfer) gapStyles(cells []carried) map[Ref]uint32 {
	has := map[Ref]bool{}
	for _, c := range cells {
		has[c.at] = true
	}
	out := map[Ref]uint32{}
	need := func(at Ref) {
		if has[at] {
			return
		}
		src := Cell{s: m.src, ref: Ref{at.Row - m.dRow, at.Column - m.dCol}}.inheritedStyle()
		if src != (Cell{s: m.dst, ref: at}).inheritedStyle() {
			out[at] = src
		}
	}
	// A block too large to walk takes only the places the destination has
	// cells in.
	const walkable = 1 << 16
	rows, cols := m.to.To.Row-m.to.From.Row+1, m.to.To.Column-m.to.From.Column+1
	if rows <= walkable/cols {
		for r := m.to.From.Row; r <= m.to.To.Row; r++ {
			for c := m.to.From.Column; c <= m.to.To.Column; c++ {
				need(Ref{r, c})
			}
		}
		return out
	}
	m.dst.data.inside(m.to, func(r *row, i int) { need(Ref{int(r.num), int(r.cells[i].col)}) })
	return out
}

// gatherSizes reads the settings of whole rows and whole columns of the block.
func (m *transfer) gatherSizes() (rows []rowExt, cols []colRun) {
	if m.from.From.Column == 1 && m.from.To.Column == MaxColumns {
		for n := m.from.From.Row; n <= m.from.To.Row && n-m.from.From.Row < MaxColumns; n++ {
			var e rowExt
			if r := m.src.data.row(n); r != nil && r.ext != nil {
				e = *r.ext
				e.cells, e.before = nil, ""
			}
			rows = append(rows, e)
		}
	}
	if m.from.From.Row == 1 && m.from.To.Row == MaxRows {
		for n := m.from.From.Column; n <= m.from.To.Column; n++ {
			cols = append(cols, m.src.columnInfo(n))
		}
	}
	return rows, cols
}

func (m *transfer) putSizes(rows []rowExt, cols []colRun) {
	apply := func(s *Sheet, n int, e rowExt) {
		r := s.data.row(n)
		if r == nil {
			if e.attrs == "" && !e.hasHeight && !e.hidden && e.outline == 0 && !e.customFormat && !e.collapsed {
				return
			}
			r = s.data.makeRow(n)
		}
		x := r.extra()
		e.cells, e.before, e.children = x.cells, x.before, x.children
		*x = e
	}
	if m.cut {
		for i := range rows {
			apply(m.src, m.from.From.Row+i, rowExt{})
		}
		for i := range cols {
			m.src.editColumn(m.from.From.Column+i, func(c *colRun) { *c = colRun{min: c.min, max: c.max} })
		}
	}
	for i, e := range rows {
		apply(m.dst, m.to.From.Row+i, e)
	}
	for i, from := range cols {
		m.dst.editColumn(m.to.From.Column+i, func(c *colRun) {
			n := c.min
			*c = from
			c.min, c.max = n, n
		})
	}
}

func (m *transfer) moveMerges() {
	var moved []Range
	for _, g := range m.src.MergedCells() {
		if within(m.from, g) {
			moved = append(moved, m.offset(g))
			if m.cut {
				m.src.Unmerge(g)
			}
		}
	}
	for _, g := range m.dst.MergedCells() {
		if within(m.to, g) {
			m.dst.Unmerge(g)
		}
	}
	for _, g := range moved {
		m.dst.addListed("mergeCells", true, el("mergeCell", "ref", g.stored()))
	}
}

// gatherLinks takes the links of the source block and clears those of the
// destination.
func (m *transfer) gatherLinks() []Hyperlink {
	var out []Hyperlink
	for _, h := range m.src.Hyperlinks() {
		if part, ok := intersect(h.Range, m.from); ok {
			h.Range = m.offset(part)
			out = append(out, h)
		}
	}
	if m.cut {
		for _, n := range m.src.listed("hyperlinks", "hyperlink") {
			if g, err := ParseRange(attr(n, "ref")); err == nil && within(m.from, g) {
				m.src.removeHyperlink(n)
			}
		}
	}
	m.dst.RemoveHyperlinks(m.to)
	return out
}

func (m *transfer) putLinks(links []Hyperlink) error {
	for _, h := range links {
		if m.cut {
			// A link to a place in the moved block follows it.
			h.Location, _ = adjustFormula(h.Location, m.src.name, m.edit())
		}
		if err := m.dst.SetHyperlink(h); err != nil {
			return err
		}
	}
	return nil
}

// liftTables takes the moving tables off the source sheet and rewrites their
// formulas as ones that move.
func (m *transfer) liftTables(moving []*Table) {
	move := m.edit()
	for _, t := range moving {
		for _, c := range t.columnNodes() {
			for _, name := range []string{"calculatedColumnFormula", "totalsRowFormula"} {
				n := c.Child(nsMain, name)
				if f, err := calc.Parse(textOf(n)); err == nil {
					if g, changed := f.Moved(move); changed && n.SetText(g.Format(calc.Stored())) == nil {
						t.x.touch()
					}
				}
			}
		}
		m.src.tables = slices.DeleteFunc(m.src.tables, func(o *Table) bool { return o == t })
	}
}

// landTables puts the moving tables on the destination sheet.
func (m *transfer) landTables(moving []*Table) error {
	for _, t := range moving {
		to := m.offset(t.Range())
		if !m.same() {
			if err := m.rehome(t); err != nil {
				return err
			}
		}
		t.setRange(to)
		m.dst.tables = append(m.dst.tables, t)
	}
	return nil
}

// rehome moves the reference to a table's part from one sheet to the other.
func (m *transfer) rehome(t *Table) error {
	rels, err := m.src.part.Relationships()
	if err != nil {
		return err
	}
	for _, n := range m.src.listed("tableParts", "tablePart") {
		if id, _ := n.Attr(nsRel, "id"); id == t.relID {
			m.src.removeListed(n)
		}
	}
	m.src.countTableParts()
	part := t.x.part
	rels.Remove(t.relID)
	to, err := m.dst.part.Relationships()
	if err != nil {
		return err
	}
	rel := to.Add(relType(m.dst.wb.pkg, relTable), part)
	prefix := relPrefix(m.dst.frame.Root(), m.dst.wb.pkg.Strict())
	if err := m.dst.addListed("tableParts", false, el("tablePart", prefix+":id", rel.ID)); err != nil {
		return err
	}
	m.dst.countTableParts()
	t.s, t.relID = m.dst, rel.ID
	return nil
}

// moveOthers moves what only a cut takes along: the filter buttons, the
// anchors of drawings and the source of pivot tables.
func (m *transfer) moveOthers() {
	s := m.src
	if m.same() {
		if n := s.root().Child(nsMain, "autoFilter"); !n.IsZero() {
			if g, err := ParseRange(attr(n, "ref")); err == nil && within(m.from, g) {
				setAttr(n, "ref", m.offset(g).stored())
			}
		}
		m.moveDrawings()
	}
	for _, x := range s.wb.partsOfType(ctPivotCache) {
		src := x.root().Child(nsMain, "cacheSource").Child(nsMain, "worksheetSource")
		if !strings.EqualFold(attr(src, "sheet"), s.name) {
			continue
		}
		if g, err := ParseRange(attr(src, "ref")); err == nil && within(m.from, g) {
			setAttr(src, "ref", m.offset(g).stored())
			setAttr(src, "sheet", m.dst.name)
			x.touch()
		}
	}
}

// moveDrawings moves the pictures, shapes and charts that lie wholly on the
// moved cells.
func (m *transfer) moveDrawings() {
	for _, part := range m.src.related(relDrawing) {
		x, err := m.src.wb.xml(part)
		if err != nil {
			m.src.defect("xlsx.references-not-adjusted", diag.Dropped, err.Error(), Ref{})
			continue
		}
		changed := false
		for anchor := range everyAnchor(x.root()) {
			from, to := anchor.Child(nsSD, "from"), anchor.Child(nsSD, "to")
			if from.IsZero() || to.IsZero() {
				continue
			}
			inside := true
			for _, n := range []struct{ row, col string }{
				{textOf(from.Child(nsSD, "row")), textOf(from.Child(nsSD, "col"))},
				{textOf(to.Child(nsSD, "row")), textOf(to.Child(nsSD, "col"))}} {
				inside = inside && m.from.Contains(Ref{atoi(n.row) + 1, atoi(n.col) + 1})
			}
			if !inside {
				continue
			}
			for _, corner := range []struct {
				name string
				by   int
			}{{"row", m.dRow}, {"col", m.dCol}} {
				for _, c := range [...]string{"from", "to"} {
					n := anchor.Child(nsSD, c).Child(nsSD, corner.name)
					if n.SetText(itoa(atoi(textOf(n))+corner.by)) == nil {
						changed = true
					}
				}
			}
		}
		if changed {
			x.touch()
		}
	}
}
