package spreadsheet

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// loadAll reads every worksheet, so that the references in them can be
// followed. One that cannot be read is left as it is and listed as a defect.
func (w *Workbook) loadAll() []*Sheet {
	var out []*Sheet
	for _, s := range w.sheets {
		if s.kind != Worksheet {
			continue
		}
		if err := s.Load(); err != nil {
			w.defect("xlsx.references-not-adjusted", diag.Dropped, "", err.Error())
			continue
		}
		out = append(out, s)
	}
	return out
}

// partsOfType returns the parts with a content type, as trees.
func (w *Workbook) partsOfType(contentType string) []*xpart {
	var out []*xpart
	for p := range w.pkg.Parts() {
		if p.ContentType() != contentType {
			continue
		}
		if x, err := w.xml(p); err == nil {
			out = append(out, x)
		} else {
			w.defect("xlsx.references-not-adjusted", diag.Dropped, p.Name(), err.Error())
		}
	}
	return out
}

const (
	ctChart      = "application/vnd.openxmlformats-officedocument.drawingml.chart+xml"
	ctDrawing    = "application/vnd.openxmlformats-officedocument.drawing+xml"
	ctPivotTable = ctPrefix + "pivotTable+xml"
	ctPivotCache = ctPrefix + "pivotCacheDefinition+xml"
)

// rewriter returns the new text of a formula found on the sheet host, "" for
// the workbook, and whether it differs. at is the cell the formula is for, the
// first one for a rule, and zero for a formula of no cell.
type rewriter func(text, host string, at Ref) (string, bool)

// rewriteElement replaces the formula that is the text of n.
func rewriteElement(n markup.Node, host string, at Ref, fn rewriter) bool {
	if n.IsZero() {
		return false
	}
	text, changed := fn(textOf(n), host, at)
	return changed && n.SetText(text) == nil
}

// rewriteFormulas passes every formula of the workbook through fn. positional
// says that the answer depends on the cell, not only on the text.
func (w *Workbook) rewriteFormulas(sheets []*Sheet, positional bool, fn rewriter) {
	for _, s := range sheets {
		s.rewriteCells(positional, fn)
	}
	w.rewriteOutsideCells(sheets, fn)
}

// rewriteOutsideCells passes through fn the formulas that are not in a cell:
// those of rules, tables, names and charts.
func (w *Workbook) rewriteOutsideCells(sheets []*Sheet, fn rewriter) {
	for _, s := range sheets {
		s.rewriteRules(fn)
		for _, t := range s.Tables() {
			changed := false
			g := t.Range()
			at := Ref{g.From.Row + t.HeaderRows(), g.From.Column}
			for i, c := range t.columnNodes() {
				for _, name := range []string{"calculatedColumnFormula", "totalsRowFormula"} {
					cell := Ref{at.Row, at.Column + i}
					if name == "totalsRowFormula" {
						cell.Row = g.To.Row
					}
					changed = rewriteElement(c.Child(nsMain, name), s.name, cell, fn) || changed
				}
			}
			if changed {
				t.x.touch()
			}
		}
	}
	names := false
	for _, n := range w.nameNodes() {
		names = rewriteElement(n, w.scopeOf(n), Ref{}, fn) || names
	}
	if names {
		w.book.touch()
	}
	for _, x := range w.partsOfType(ctChart) {
		changed := false
		for n := range x.root().Descendants() {
			if n.Is(nsChart, "f") {
				changed = rewriteElement(n, "", Ref{}, fn) || changed
			}
		}
		if changed {
			x.touch()
		}
	}
}

func (s *Sheet) rewriteCells(positional bool, fn rewriter) {
	done := map[uint32]uint32{}
	for i := range s.data.rows {
		r := &s.data.rows[i]
		for j, id := range r.formulas {
			if id == 0 {
				continue
			}
			to, ok := done[id]
			if !ok || positional {
				to = id
				f := s.data.formula(id)
				at := Ref{int(r.num), int(r.cells[j].col)}
				if text, changed := fn(f.text, s.name, at); changed {
					if a, ok := s.anchors[f.si]; ok && f.kind == SharedFormula && a.text == f.text {
						a.text = text
						s.anchors[f.si] = a
					}
					f.text = text
					to = s.data.intern(f)
					s.changed()
				}
				done[id] = to
			}
			r.formulas[j] = to
		}
	}
}

// rewriteRules passes the formulas of conditional formats, validations and
// hyperlinks through fn.
func (s *Sheet) rewriteRules(fn rewriter) {
	changed := false
	rule := func(n markup.Node, at Ref) {
		for d := range n.Descendants() {
			switch {
			case d.Is(nsMain, "formula"), d.Is(nsMain, "formula1"), d.Is(nsMain, "formula2"), d.Is(nsXM, "f"):
				changed = rewriteElement(d, s.name, at, fn) || changed
			case d.Is(nsMain, "cfvo") && attr(d, "type") == "formula":
				if text, c := fn(attr(d, "val"), s.name, at); c {
					setAttr(d, "val", text)
					changed = true
				}
			}
		}
	}
	for _, r := range s.rules() {
		var at Ref
		if list := r.ranges(); len(list) > 0 {
			at = list[0].From
		}
		rule(r.node, at)
	}
	// Sparklines are among the other extensions.
	for n := range s.frame.Root().Child(nsMain, "extLst").Elements() {
		for l := range n.Elements() {
			if l.LocalName() != "conditionalFormattings" && l.LocalName() != "dataValidations" {
				rule(l, Ref{})
			}
		}
	}
	for _, n := range s.listed("hyperlinks", "hyperlink") {
		if text, c := fn(attr(n, "location"), s.name, Ref{}); c {
			setAttr(n, "location", text)
			changed = true
		}
	}
	if changed {
		s.changed()
	}
}

// adjust applies one edit to every formula of the workbook.
func (w *Workbook) adjust(sheets []*Sheet, edit calc.Edit) {
	w.rewriteFormulas(sheets, false, func(text, host string, _ Ref) (string, bool) {
		return adjustFormula(text, host, edit)
	})
}

// shift is rows or columns inserted (count above 0) or deleted (below 0) at a
// position.
type shift struct {
	rows      bool
	at, count int
}

func (e shift) limit() int {
	if e.rows {
		return MaxRows
	}
	return MaxColumns
}

// position returns where row or column n goes; false when it is deleted or
// pushed off the sheet.
func (e shift) position(n int) (int, bool) {
	switch {
	case n < e.at:
		return n, true
	case e.count < 0 && n < e.at-e.count:
		return e.at, false
	}
	n += e.count
	return min(n, e.limit()), n <= e.limit()
}

// span moves the ends of a stretch of rows or columns.
func (e shift) span(from, to int) (int, int, bool) {
	// Whole rows and columns stay whole.
	if from == 1 && to == e.limit() {
		return from, to, true
	}
	if e.count > 0 {
		f, ok := e.position(from)
		t, _ := e.position(to)
		return f, t, ok
	}
	f, _ := e.position(from)
	t, ok := e.position(to)
	if !ok {
		t = e.at - 1
	}
	return f, t, t >= f
}

func (e shift) apply(g Range) (Range, bool) {
	var ok bool
	if e.rows {
		g.From.Row, g.To.Row, ok = e.span(g.From.Row, g.To.Row)
	} else {
		g.From.Column, g.To.Column, ok = e.span(g.From.Column, g.To.Column)
	}
	return g, ok
}

func (e shift) ref(r Ref) (Ref, bool) {
	var ok bool
	if e.rows {
		r.Row, ok = e.position(r.Row)
	} else {
		r.Column, ok = e.position(r.Column)
	}
	return r, ok
}

// splits reports whether the change would leave only part of the range as it
// was: rows or columns inserted inside it, or some of them deleted.
func (e shift) splits(g Range) bool {
	from, to := g.From.Column, g.To.Column
	if e.rows {
		from, to = g.From.Row, g.To.Row
	}
	if e.count > 0 {
		return e.at > from && e.at <= to
	}
	end := e.at - e.count - 1
	return e.at <= to && end >= from && !(e.at <= from && end >= to)
}

func (e shift) edit(sheet string) calc.Edit {
	switch {
	case e.rows && e.count > 0:
		return calc.InsertRows{Sheet: sheet, Row: e.at, Count: e.count}
	case e.rows:
		return calc.DeleteRows{Sheet: sheet, Row: e.at, Count: -e.count}
	case e.count > 0:
		return calc.InsertColumns{Sheet: sheet, Column: e.at, Count: e.count}
	}
	return calc.DeleteColumns{Sheet: sheet, Column: e.at, Count: -e.count}
}

// InsertRows inserts n empty rows above row at. Cells, merged ranges, tables,
// names, formulas, conditional formats, validations, links, comments, drawings
// and charts that refer to what moves are adjusted. A validation or conditional
// format that ends just above the new rows is extended over them. It refuses to split an
// array formula or to push cells off the sheet.
func (s *Sheet) InsertRows(at, n int) error { return s.shift(shift{true, at, n}, n) }

// DeleteRows deletes n rows from row at, adjusting what refers to them; a
// reference to a deleted cell becomes #REF!. The header row of a table can
// only go with the whole table.
func (s *Sheet) DeleteRows(at, n int) error { return s.shift(shift{true, at, -n}, n) }

// InsertColumns is [Sheet.InsertRows] for columns, to the left of column at: a
// validation or conditional format that ends in the column before is extended.
func (s *Sheet) InsertColumns(at, n int) error { return s.shift(shift{false, at, n}, n) }

// DeleteColumns is [Sheet.DeleteRows] for columns.
func (s *Sheet) DeleteColumns(at, n int) error { return s.shift(shift{false, at, -n}, n) }

func (s *Sheet) shift(e shift, n int) error {
	if err := s.Load(); err != nil {
		return err
	}
	if n < 0 || e.at < 1 || e.at > e.limit() || n > e.limit() || e.count < 0 && e.at-1+n > e.limit() {
		return invalid("xlsx.invalid-reference", "the rows or columns are not on the sheet")
	}
	if n == 0 {
		return nil
	}
	w := s.wb
	sheets := w.loadAll()
	if err := s.checkShift(e); err != nil {
		return err
	}
	// The cells of a shared formula may move apart, so those that could be
	// affected get formulas of their own.
	formulas := false
	apart := map[*Sheet]map[int32]bool{}
	for _, o := range sheets {
		formulas = formulas || len(o.data.formulas) > 0
		groups := map[int32]bool{}
		for si, a := range o.anchors {
			if o == s || strings.ContainsAny(a.text, "![") {
				groups[si] = true
			}
		}
		if _, err := o.split(groups); err != nil {
			return err
		}
		apart[o] = groups
	}
	for _, o := range sheets {
		if len(apart[o]) > 0 {
			if err := o.unshare(apart[o]); err != nil {
				return err
			}
			o.changed()
		}
	}
	s.rebaseRules(e)
	s.dropColumnRefs(sheets, e)
	headers := s.shiftTables(e)
	s.shiftCells(e)
	for _, h := range headers {
		(Cell{s: s, ref: h.at}).SetString(h.name)
	}
	w.adjust(sheets, e.edit(s.name))
	s.shiftRanges(e)
	s.shiftNotes(e)
	s.shiftDrawings(e)
	s.shiftPivots(e)
	s.changed()
	if formulas {
		w.dropCalcChain()
		w.recalculateOnOpen()
	}
	w.stale()
	return nil
}

// rebaseRules prepares the rules whose first cell is about to be deleted:
// their relative references are written for that cell, so they are rewritten
// for the first one that stays.
func (s *Sheet) rebaseRules(e shift) {
	if e.count >= 0 {
		return
	}
	for _, r := range s.rules() {
		list := r.ranges()
		for _, g := range list {
			if _, ok := e.apply(g); !ok {
				continue
			}
			first := g.From
			if _, ok := e.ref(first); !ok {
				if e.rows {
					first.Row = e.at - e.count
				} else {
					first.Column = e.at - e.count
				}
			}
			if anchor := list[0].From; first != anchor {
				if _, ok := e.ref(anchor); !ok {
					r.formulas(func(_ int, text string) string { return ruleText(text, anchor, first) })
					s.changed()
				}
			}
			break
		}
	}
}

// checkShift refuses what cannot be done, before anything is changed.
func (s *Sheet) checkShift(e shift) error {
	if e.count > 0 {
		if g, ok := s.data.bounds(); ok {
			last := g.To.Column
			if e.rows {
				last = g.To.Row
			}
			if last >= e.at && last+e.count > e.limit() {
				return invalid("xlsx.off-sheet", "cells would be pushed off the sheet")
			}
		}
	}
	for _, a := range s.data.arrays {
		if e.splits(a) {
			return invalid("xlsx.part-of-array", "the array formula in "+a.From.String()+" cannot be split")
		}
	}
	for _, t := range s.Tables() {
		g := t.Range()
		if _, ok := e.apply(g); !ok || e.count > 0 || !e.rows {
			continue
		}
		deleted := func(row int) bool { return row >= e.at && row < e.at-e.count }
		h, _ := e.apply(g)
		if t.HeaderRows() > 0 && deleted(g.From.Row) || t.TotalsRows() > 0 && deleted(g.To.Row) ||
			h.To.Row-h.From.Row < t.HeaderRows()+t.TotalsRows() {
			return invalid("xlsx.table-rows", "the table "+t.Name()+" needs its header, totals and a row of data")
		}
	}
	rels, err := s.part.Relationships()
	if err != nil {
		return err
	}
	for rel := range rels.ByType(relPivotTable) {
		if part := rels.Part(rel); part != nil {
			x, err := s.wb.xml(part)
			if err != nil {
				return err
			}
			if g, err := ParseRange(attr(x.root().Child(nsMain, "location"), "ref")); err == nil && e.splits(g) {
				return invalid("xlsx.pivot-table", "a pivot table cannot be split")
			}
		}
	}
	return nil
}

// shiftCells moves the cells and the settings of rows and columns.
func (s *Sheet) shiftCells(e shift) {
	d := &s.data
	if e.rows {
		out := d.rows[:0]
		for _, r := range d.rows {
			n, ok := e.position(int(r.num))
			if !ok {
				d.count -= len(r.cells)
				if r.ext != nil && r.ext.before != "" {
					d.tail = r.ext.before + d.tail
				}
				continue
			}
			r.num = int32(n)
			out = append(out, r)
		}
		clear(d.rows[len(out):])
		d.rows = out
	} else {
		for i := range d.rows {
			r := &d.rows[i]
			out := 0
			var extras map[uint16]cellExtra
			for j, c := range r.cells {
				col, ok := e.position(int(c.col))
				if !ok {
					d.count--
					continue
				}
				if r.ext != nil {
					if x, ok := r.ext.cells[c.col]; ok {
						if extras == nil {
							extras = map[uint16]cellExtra{}
						}
						extras[uint16(col)] = x
					}
				}
				c.col = uint16(col)
				r.cells[out] = c
				if r.formulas != nil {
					r.formulas[out] = r.formulas[j]
				}
				out++
			}
			r.cells = r.cells[:out]
			if r.formulas != nil {
				r.formulas = r.formulas[:out]
			}
			if r.ext != nil {
				r.ext.cells = extras
			}
		}
		var cols []colRun
		for _, c := range s.cols {
			var ok bool
			if c.min, c.max, ok = e.span(c.min, c.max); ok {
				cols = append(cols, c)
			}
		}
		s.cols = cols
		s.writeColumns()
	}
	// Array formulas carry their range.
	arrays := d.arrays
	d.arrays = nil
	for _, a := range arrays {
		g, ok := e.apply(a)
		if !ok {
			continue
		}
		d.arrays = append(d.arrays, g)
		if r := d.row(g.From.Row); r != nil {
			if j, ok := r.find(g.From.Column); ok {
				if id := r.formulaAt(j); id != 0 {
					f := d.formula(id)
					f.ref = g.stored()
					if f.kind == DataTableFormula {
						f.attrs = e.inputs(f.attrs)
					}
					r.setFormula(j, d.intern(f))
				}
			}
		}
	}
}

// inputs moves the input cells named by the attributes of a data table's
// formula, which are on its own sheet, and marks as deleted those that were
// (ECMA-376 Part 1, 18.3.1.40, del1 and del2).
func (e shift) inputs(attrs string) string { return rewriteInputs(attrs, e.ref) }

// rewriteInputs replaces each input cell named by the attributes of a data
// table's formula with what place gives for it, and marks as deleted those it
// gives nothing for.
func rewriteInputs(attrs string, place func(Ref) (Ref, bool)) string {
	var out []byte
	var deleted []string
	rawAttrs([]byte("<f"+attrs+">"), func(name, value, whole []byte) {
		if n := string(name); n == "r1" || n == "r2" {
			if r, err := ParseRef(unescape(value)); err == nil && !hasTrue(attrs, "del"+n[1:]) {
				if to, ok := place(r); ok {
					out = append(append(append(out, ' '), n+`="`...), to.String()+`"`...)
					return
				}
				deleted = append(deleted, "del"+n[1:])
			}
		}
		out = append(out, whole...)
	})
	s := string(out)
	for _, name := range deleted {
		s = dropAttrs(s, name) + " " + name + `="1"`
	}
	return s
}

// hasTrue reports whether the attributes hold name with a true value.
func hasTrue(attrs, name string) bool {
	found := false
	rawAttrs([]byte("<f"+attrs+">"), func(n, value, _ []byte) {
		found = found || string(n) == name && isTrue(unescape(value))
	})
	return found
}

// shiftList moves the ranges of a space-separated list.
func (e shift) shiftList(list string) string {
	var out []Range
	for _, g := range parseList(list) {
		if g, ok := e.apply(g); ok {
			out = append(out, g)
		}
	}
	return formatList(out)
}

// shiftRanges moves the ranges recorded around the cells.
func (s *Sheet) shiftRanges(e shift) {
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
			if g, ok := e.apply(g); ok && g.From != g.To {
				setAttr(n, "ref", g.stored())
			} else {
				gone = append(gone, n)
			}
		case n.Is(nsMain, "hyperlink"), n.Is(nsMain, "autoFilter"), n.Is(nsMain, "sortState"), n.Is(nsMain, "sortCondition"):
			g, err := ParseRange(attr(n, "ref"))
			if err != nil {
				continue
			}
			moved, ok := e.apply(g)
			if !ok {
				gone = append(gone, n)
				continue
			}
			setAttr(n, "ref", moved.stored())
			if name == "autoFilter" && !e.rows {
				shiftFilterColumns(n, e, g.From.Column, moved.From.Column)
			}
		case n.Is(nsMain, "conditionalFormatting"), n.Is(nsMain, "dataValidation") && !n.Parent().Is(nsX14, "dataValidations"),
			n.Is(nsMain, "protectedRange"), n.Is(nsMain, "ignoredError"):
			if list, ok := n.Attr("", "sqref"); ok {
				list = e.shiftList(list)
				if n.Is(nsMain, "conditionalFormatting") || n.Is(nsMain, "dataValidation") {
					list = e.grow(list)
				}
				if list == "" {
					gone = append(gone, n)
				} else {
					setAttr(n, "sqref", list)
				}
			}
		case n.Is(nsXM, "sqref"):
			list := e.shiftList(textOf(n))
			if p := n.Parent().LocalName(); p == "conditionalFormatting" || p == "dataValidation" {
				list = e.grow(list)
			}
			if list == "" {
				gone = append(gone, n.Parent())
			} else {
				n.SetText(list)
			}
		case n.Is(nsMain, "brk") && n.Parent().Is(nsMain, map[bool]string{true: "rowBreaks", false: "colBreaks"}[e.rows]):
			if at, ok := e.position(attrInt(n, "id", 0) + 1); ok {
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

// grow lengthens the ranges that end just above inserted rows, or just left of
// inserted columns: in Excel the new cells take the validation and the
// conditional formats of the row above or of the column to the left.
func (e shift) grow(list string) string {
	if e.count <= 0 {
		return list
	}
	ranges := parseList(list)
	for i := range ranges {
		to := &ranges[i].To.Column
		if e.rows {
			to = &ranges[i].To.Row
		}
		if *to == e.at-1 {
			*to = min(*to+e.count, e.limit())
		}
	}
	return formatList(ranges)
}

// shiftFilterColumns renumbers the criteria of a filter, which count from its
// left edge.
func shiftFilterColumns(filter markup.Node, e shift, oldLeft, newLeft int) {
	for n := range filter.Elements() {
		if !n.Is(nsMain, "filterColumn") {
			continue
		}
		if col, ok := e.position(oldLeft + attrInt(n, "colId", 0)); ok {
			setAttr(n, "colId", itoa(col-newLeft))
		} else {
			n.Remove()
		}
	}
}

// shiftTables moves the tables and returns the header cells to be written for
// new columns, where they are once the cells have moved.
type headerCell struct {
	at   Ref
	name string
}

func (s *Sheet) shiftTables(e shift) []headerCell {
	var headers []headerCell
	for _, t := range s.Tables() {
		old := t.Range()
		g, ok := e.apply(old)
		if !ok {
			t.remove()
			continue
		}
		if g == old {
			continue
		}
		if !e.rows {
			// Columns come and go inside the table.
			cols := t.columnNodes()
			if e.count < 0 {
				for i, c := range cols {
					if _, ok := e.position(old.From.Column + i); !ok {
						c.Remove()
					}
				}
			} else if e.splits(old) {
				used := map[string]bool{}
				next := 1
				for _, c := range cols {
					used[strings.ToLower(attr(c, "name"))] = true
					next = max(next, attrInt(c, "id", 0)+1)
				}
				before := cols[e.at-old.From.Column]
				number := 1
				for i := range e.count {
					name := "Column" + itoa(number)
					for used[strings.ToLower(name)] {
						number++
						name = "Column" + itoa(number)
					}
					used[strings.ToLower(name)] = true
					x := el("tableColumn").num("id", next+i).set("name", name)
					before.InsertXMLBefore(x.xml(before.Prefix()))
					if t.HeaderRows() > 0 {
						headers = append(headers, headerCell{Ref{g.From.Row, e.at + i}, name})
					}
				}
			}
			list := t.x.root().Child(nsMain, "tableColumns")
			list.SetAttr("", "count", itoa(len(t.columnNodes())))
		}
		t.setRange(g)
	}
	return headers
}

func (s *Sheet) shiftNotes(e shift) {
	notes, _ := s.comments()
	if notes == nil {
		return
	}
	move := func(x *xpart, nodes []markup.Node) {
		for _, n := range nodes {
			at, err := ParseRef(attr(n, "ref"))
			if err != nil {
				continue
			}
			if to, ok := e.ref(at); !ok {
				n.Remove()
				x.touch()
			} else if to != at {
				setAttr(n, "ref", to.String())
				x.touch()
			}
		}
	}
	if notes.legacy != nil {
		move(notes.legacy, commentNodes(notes.legacy))
	}
	if notes.threads != nil {
		move(notes.threads, slices.Collect(notes.threads.root().Elements()))
	}
	if notes.drawing == nil {
		return
	}
	for _, shape := range slices.Collect(notes.drawing.root().Elements()) {
		data := shape.Child(nsVMLx, "ClientData")
		if attr(data, "ObjectType") != "Note" {
			continue
		}
		at := Ref{vmlInt(data, "Row") + 1, vmlInt(data, "Column") + 1}
		to, ok := e.ref(at)
		switch {
		case !at.Valid():
		case !ok:
			shape.Remove()
			notes.drawing.touch()
		case to != at:
			data.Child(nsVMLx, "Row").SetText(itoa(to.Row - 1))
			data.Child(nsVMLx, "Column").SetText(itoa(to.Column - 1))
			// The box moves with its cell.
			anchor := data.Child(nsVMLx, "Anchor")
			parts := strings.Split(textOf(anchor), ",")
			if len(parts) == 8 {
				for _, i := range []int{0, 4} {
					if e.rows {
						i += 2
					}
					v := atoi(parts[i]) + (to.Row - at.Row) + (to.Column - at.Column)
					parts[i] = " " + itoa(max(v, 0))
				}
				anchor.SetText(strings.TrimSpace(strings.Join(parts, ",")))
			}
			notes.drawing.touch()
		}
	}
}

// drawingsOf returns the drawing parts of a sheet.
func (s *Sheet) related(typ string) []*opc.Part {
	rels, err := s.part.Relationships()
	if err != nil {
		return nil
	}
	var out []*opc.Part
	for rel := range rels.ByType(typ) {
		if p := rels.Part(rel); p != nil {
			out = append(out, p)
		}
	}
	return out
}

// shiftDrawings moves the cells that pictures, shapes and charts are anchored
// to.
func (s *Sheet) shiftDrawings(e shift) {
	for _, part := range s.related(relDrawing) {
		x, err := s.wb.xml(part)
		if err != nil {
			s.defect("xlsx.references-not-adjusted", diag.Dropped, err.Error(), Ref{})
			continue
		}
		name := "col"
		if e.rows {
			name = "row"
		}
		changed := false
		for n := range x.root().Descendants() {
			if !n.Is(nsSD, "from") && !n.Is(nsSD, "to") {
				continue
			}
			c := n.Child(nsSD, name)
			old := atoi(textOf(c)) + 1
			// An anchor in deleted rows goes to where they were.
			to, _ := e.position(old)
			if to != old && c.SetText(itoa(to-1)) == nil {
				changed = true
			}
		}
		if changed {
			x.touch()
		}
	}
}

// shiftPivots moves pivot tables on the sheet and the source ranges of pivot
// caches that read it.
func (s *Sheet) shiftPivots(e shift) {
	move := func(x *xpart, n markup.Node) {
		g, err := ParseRange(attr(n, "ref"))
		if err != nil {
			return
		}
		if to, ok := e.apply(g); ok && to != g {
			setAttr(n, "ref", to.stored())
			x.touch()
		}
	}
	for _, part := range s.related(relPivotTable) {
		if x, err := s.wb.xml(part); err == nil {
			move(x, x.root().Child(nsMain, "location"))
		}
	}
	for _, x := range s.wb.partsOfType(ctPivotCache) {
		src := x.root().Child(nsMain, "cacheSource").Child(nsMain, "worksheetSource")
		if strings.EqualFold(attr(src, "sheet"), s.name) {
			move(x, src)
		}
	}
}
