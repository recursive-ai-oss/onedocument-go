package spreadsheet

import (
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

func itoa(n int) string { return strconv.Itoa(n) }

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// checkSheetName applies Excel's rules to the name of a sheet other than s.
func (w *Workbook) checkSheetName(name string, s *Sheet) error {
	n := len(utf16.Encode([]rune(name)))
	if n == 0 || n > 31 || strings.ContainsAny(name, `[]:*?/\`) || strings.HasPrefix(name, "'") ||
		strings.HasSuffix(name, "'") || strings.EqualFold(name, "History") {
		return invalid("xlsx.sheet-name", "not a name for a sheet: "+strconv.Quote(name))
	}
	if o := w.Sheet(name); o != nil && o != s {
		return invalid("xlsx.sheet-name", "there is already a sheet named "+strconv.Quote(name))
	}
	return nil
}

// AddSheet adds an empty worksheet after the last.
func (w *Workbook) AddSheet(name string) (*Sheet, error) {
	if err := w.usable(); err != nil {
		return nil, err
	}
	if err := w.checkSheetName(name, nil); err != nil {
		return nil, err
	}
	space := w.space()
	part, err := w.newPart("worksheets/sheet#", ".xml", ctWorksheet, el("worksheet").add(el("sheetData")).document("", space))
	if err != nil {
		return nil, err
	}
	return w.attach(name, part, relWorksheet)
}

// attach lists a sheet part, related to the workbook as typ says, as the last
// sheet.
func (w *Workbook) attach(name string, part *opc.Part, typ string) (*Sheet, error) {
	rel := w.main().Add(relType(w.pkg, typ), part)
	id := 1
	for _, o := range w.sheets {
		id = max(id, o.id+1)
	}
	root := w.book.root()
	list, err := ensure(root, workbookOrder, "sheets")
	if err != nil {
		return nil, err
	}
	n, err := appendElem(list, el("sheet", "name", name).num("sheetId", id).
		set(relPrefix(root, w.pkg.Strict())+":id", rel.ID))
	if err != nil {
		return nil, err
	}
	w.book.touch()
	s := &Sheet{wb: w, node: n, name: name, id: id, part: part, relID: rel.ID}
	w.sheets = append(w.sheets, s)
	w.stale()
	// Excel's chain of formulas names sheets by position.
	w.dropCalcChain()
	return s, nil
}

// order returns the names of the sheets in tab order.
func (w *Workbook) order() []string {
	out := make([]string, len(w.sheets))
	for i, s := range w.sheets {
		out[i] = s.name
	}
	return out
}

// SetName renames the sheet, and with it every reference in formulas, names,
// links, charts and pivot tables.
func (s *Sheet) SetName(name string) error {
	if s == nil {
		return noSheet()
	}
	w := s.wb
	if err := w.checkSheetName(name, s); err != nil {
		return err
	}
	if name == s.name {
		return nil
	}
	sheets := w.loadAll()
	edit := calc.RenameSheet{From: s.name, To: name}
	w.adjust(sheets, edit)
	for _, x := range w.partsOfType(ctPivotCache) {
		src := x.root().Child(nsMain, "cacheSource").Child(nsMain, "worksheetSource")
		if strings.EqualFold(attr(src, "sheet"), s.name) {
			setAttr(src, "sheet", name)
			x.touch()
		}
	}
	s.name = name
	setAttr(s.node, "name", name)
	w.book.touch()
	w.stale()
	return nil
}

// reorder records a new order of the sheets, keeping what refers to them by
// position: the scopes of names and the active tab. A name scoped to a sheet
// that is gone is removed.
func (w *Workbook) reorder(sheets []*Sheet) {
	old := w.sheets
	moved := func(i int) int {
		if i < 0 || i >= len(old) {
			return -1
		}
		return slices.Index(sheets, old[i])
	}
	for _, n := range w.nameNodes() {
		if i := attrInt(n, "localSheetId", -1); i >= 0 {
			if j := moved(i); j >= 0 {
				setAttr(n, "localSheetId", itoa(j))
			} else {
				n.Remove()
			}
		}
	}
	w.pruneNames()
	for v := range w.book.root().Child(nsMain, "bookViews").Elements() {
		for _, name := range []string{"activeTab", "firstSheet"} {
			i := attrInt(v, name, 0)
			j := moved(i)
			if j < 0 {
				// The tab is gone: the nearest visible one takes its place.
				j = 0
				for k, s := range sheets {
					if s.state == Visible {
						j = k
						if k >= i {
							break
						}
					}
				}
			}
			if _, ok := v.Attr("", name); ok || j != 0 {
				setAttr(v, name, itoa(j))
			}
		}
	}
	w.sheets = sheets
	w.book.touch()
	w.stale()
}

// MoveSheet puts the sheet at position to in tab order, from 0.
func (w *Workbook) MoveSheet(s *Sheet, to int) error {
	from := slices.Index(w.sheets, s)
	if from < 0 || to < 0 || to >= len(w.sheets) {
		return invalid("xlsx.no-sheet", "there is no such sheet or position")
	}
	if from == to {
		return nil
	}
	all := w.loadAll()
	before := w.order()
	sheets := slices.Delete(slices.Clone(w.sheets), from, from+1)
	sheets = slices.Insert(sheets, to, s)
	list := s.node.Parent()
	for _, o := range sheets {
		if err := list.AppendChild(o.node); err != nil {
			return err
		}
	}
	w.reorder(sheets)
	// A 3-D reference keeps its ends in order.
	w.adjust(all, calc.MoveSheet{Sheet: s.name, Before: before, After: w.order()})
	w.dropCalcChain()
	return nil
}

// RemoveSheet deletes a sheet and the parts only it uses. References to it
// become #REF!. A workbook keeps at least one visible sheet.
func (w *Workbook) RemoveSheet(s *Sheet) error {
	i := slices.Index(w.sheets, s)
	if i < 0 {
		return noSheet()
	}
	if w.visibleBesides(s) == 0 {
		return invalid("xlsx.no-visible-sheet", "a workbook needs a visible sheet")
	}
	sheets := w.loadAll()
	sheets = slices.DeleteFunc(sheets, func(o *Sheet) bool { return o == s })
	edit := calc.DeleteSheet{Sheet: s.name, Order: w.order()}
	// References to the tables of the sheet go with them.
	for _, t := range s.Tables() {
		t.dropColumns(sheets, t.columnNames())
	}
	if err := s.node.Remove(); err != nil {
		return err
	}
	w.reorder(slices.Delete(slices.Clone(w.sheets), i, i+1))
	w.main().Remove(s.relID)
	if s.part != nil {
		w.removeTree(s.part)
	}
	w.adjust(sheets, edit)
	w.dropCalcChain()
	w.recalculateOnOpen()
	s.once.Do(func() {})
	s.err = invalid("xlsx.no-sheet", "the sheet has been removed")
	s.data, s.frame, s.anchors, s.part = store{}, nil, nil, nil
	return nil
}

// copyPart copies a part and the parts it refers to, but for pictures and
// printer settings, which the copy shares.
func (w *Workbook) copyPart(p *opc.Part, done map[*opc.Part]*opc.Part) (*opc.Part, error) {
	if c, ok := done[p]; ok {
		return c, nil
	}
	if strings.HasPrefix(p.ContentType(), "image/") || strings.HasSuffix(p.ContentType(), "printerSettings") ||
		p.ContentType() == ctPivotCache {
		return p, nil
	}
	data, err := p.Data()
	if err != nil {
		return nil, err
	}
	ext := path.Ext(p.Name())
	stem := strings.TrimRight(strings.TrimSuffix(p.Name(), ext), "0123456789")
	c, err := w.newPart(stem+"#", ext, p.ContentType(), slices.Clone(data))
	if err != nil {
		return nil, err
	}
	done[p] = c
	return c, w.copyRels(p, c, done)
}

// copyRels gives to the relationships of from, under the same ids, to copies
// of the targets.
func (w *Workbook) copyRels(from, to *opc.Part, done map[*opc.Part]*opc.Part) error {
	source, err := from.Relationships()
	if err != nil {
		return err
	}
	target, err := to.Relationships()
	if err != nil {
		return err
	}
	for rel := range source.All() {
		if p := source.Part(rel); p != nil {
			c, err := w.copyPart(p, done)
			if err != nil {
				return err
			}
			rel.Target = c.Name()
		}
		target.Set(rel)
	}
	return nil
}

// CopySheet adds a copy of a worksheet after the last sheet: its cells and
// settings, tables (under new names), comments, drawings, charts and the names
// scoped to it.
func (w *Workbook) CopySheet(src *Sheet, name string) (*Sheet, error) {
	if !slices.Contains(w.sheets, src) {
		return nil, noSheet()
	}
	if err := src.Load(); err != nil {
		return nil, err
	}
	if err := w.checkSheetName(name, nil); err != nil {
		return nil, err
	}
	doc, err := markup.Parse(slices.Clone(src.frame.Bytes()), markup.WithLimits(w.lim))
	if err != nil {
		return nil, err
	}
	part, err := w.newPart("worksheets/sheet#", ".xml", ctWorksheet, nil)
	if err != nil {
		return nil, err
	}
	done := map[*opc.Part]*opc.Part{src.part: part}
	if err := w.copyRels(src.part, part, done); err != nil {
		return nil, err
	}
	_, lastTable := w.tableIdentity(nil)
	block := w.nextShapeBlock()
	s, err := w.attach(name, part, relWorksheet)
	if err != nil {
		return nil, err
	}
	s.once.Do(func() {})
	s.frame, s.data = doc, src.data.clone()
	s.anchors, s.cols = maps.Clone(src.anchors), slices.Clone(src.cols)
	for view := range doc.Root().Child(nsMain, "sheetViews").Elements() {
		view.RemoveAttr("", "tabSelected")
	}
	s.changed()
	// Table names are unique in a workbook.
	for _, t := range s.Tables() {
		lastTable++
		base := t.Name()
		for n := 2; ; n++ {
			if w.checkTableName(base+"_"+itoa(n), t.x) == nil {
				base += "_" + itoa(n)
				break
			}
		}
		setAttr(t.x.root(), "id", itoa(lastTable))
		setAttr(t.x.root(), "name", base)
		setAttr(t.x.root(), "displayName", base)
		t.x.touch()
	}
	s.renumberNotes(block)
	edit := calc.RenameSheet{From: src.name, To: name}
	rename := func(text, host string, _ Ref) (string, bool) { return adjustFormula(text, host, edit) }
	s.rewriteCells(false, rename)
	s.rewriteRules(rename)
	for from, to := range done {
		if from.ContentType() != ctChart {
			continue
		}
		x, err := w.xml(to)
		if err != nil {
			return nil, err
		}
		changed := false
		for n := range x.root().Descendants() {
			if n.Is(nsChart, "f") {
				changed = rewriteElement(n, "", Ref{}, rename) || changed
			}
		}
		if changed {
			x.touch()
		}
	}
	// The sheet's own names go with it. A name of the workbook that points
	// into the sheet gets a twin of the copy's own, as in Excel.
	names := w.Names()
	own := map[string]bool{}
	for _, d := range names {
		if d.Sheet == src.name {
			own[strings.ToLower(d.Name)] = true
		}
	}
	for _, d := range names {
		if d.Sheet != "" && d.Sheet != src.name {
			continue
		}
		formula, changed := adjustFormula(d.Formula, src.name, edit)
		if d.Sheet == "" && (!changed || own[strings.ToLower(d.Name)]) {
			continue
		}
		d.Sheet, d.Formula = name, formula
		if err := w.DefineName(d); err != nil {
			return nil, err
		}
	}
	if len(s.data.formulas) > 0 {
		w.recalculateOnOpen()
	}
	return s, nil
}

// renumberNotes gives the note boxes and threads of a copied sheet numbers of
// their own.
func (s *Sheet) renumberNotes(block int) {
	notes, _ := s.comments()
	if notes == nil {
		return
	}
	if notes.drawing != nil {
		id := block * 1024
		for n := range notes.drawing.root().Descendants() {
			if n.Is(nsVMLo, "idmap") {
				setAttr(n, "data", itoa(block))
			} else if strings.HasPrefix(attr(n, "id"), "_x0000_s") {
				id++
				setAttr(n, "id", "_x0000_s"+itoa(id))
			}
		}
		notes.drawing.touch()
	}
	if notes.threads == nil {
		return
	}
	ids := map[string]string{}
	for n := range notes.threads.root().Elements() {
		old := attr(n, "id")
		ids[old] = guid("copy", s.name, old)
		setAttr(n, "id", ids[old])
		if parent := attr(n, "parentId"); parent != "" {
			setAttr(n, "parentId", ids[parent])
		}
	}
	notes.threads.touch()
	if notes.legacy != nil {
		for n := range notes.legacy.root().Child(nsMain, "authors").Elements() {
			if old, ok := strings.CutPrefix(textOf(n), "tc="); ok && ids[old] != "" {
				n.SetText("tc=" + ids[old])
			}
		}
		notes.legacy.touch()
	}
}
