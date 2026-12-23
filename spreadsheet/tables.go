package spreadsheet

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// Table is a table of a worksheet (ECMA-376 Part 1, 18.5).
type Table struct {
	s     *Sheet
	x     *xpart
	relID string
}

// TableColumn is one column of a table.
type TableColumn struct {
	Name string
	// TotalsFunction is the function of the totals row, such as "sum", and
	// TotalsLabel the text there instead.
	TotalsFunction string
	TotalsLabel    string
	// Formula is the formula the column is filled with, without "=".
	Formula string
}

// TableOptions says how [Sheet.AddTable] makes a table. The zero value is a
// table with a header row in the style Excel gives new tables.
type TableOptions struct {
	// Style is a table style; "" is "TableStyleMedium2".
	Style string
	// NoHeader makes a table without a header row.
	NoHeader bool
}

// Tables returns the tables of the sheet.
func (s *Sheet) Tables() []*Table {
	if !s.ok() {
		return nil
	}
	s.tablesOnce.Do(func() {
		rels, err := s.part.Relationships()
		if err != nil {
			s.defect("xlsx.table-unreadable", diag.Dropped, err.Error(), Ref{})
			return
		}
		for _, n := range s.listed("tableParts", "tablePart") {
			id, _ := n.Attr(nsRel, "id")
			rel, ok := rels.ByID(id)
			var x *xpart
			if ok {
				if part := rels.Part(rel); part != nil {
					x, err = s.wb.xml(part)
				}
			}
			if x == nil || err != nil || !x.root().Is(nsMain, "table") {
				s.defect("xlsx.table-unreadable", diag.Dropped, "a table cannot be read", Ref{})
				continue
			}
			s.tables = append(s.tables, &Table{s, x, id})
		}
	})
	return slices.Clone(s.tables)
}

// Name returns the name formulas refer to the table by.
func (t *Table) Name() string {
	if n := attr(t.x.root(), "displayName"); n != "" {
		return n
	}
	return attr(t.x.root(), "name")
}

// Range returns the cells of the table, header and totals rows included.
func (t *Table) Range() Range {
	g, _ := ParseRange(attr(t.x.root(), "ref"))
	return g
}

// HeaderRows returns the number of header rows, 0 or 1.
func (t *Table) HeaderRows() int { return attrInt(t.x.root(), "headerRowCount", 1) }

// TotalsRows returns the number of totals rows, 0 or 1.
func (t *Table) TotalsRows() int { return attrInt(t.x.root(), "totalsRowCount", 0) }

// Style returns the name of the table style.
func (t *Table) Style() string { return attr(t.x.root().Child(nsMain, "tableStyleInfo"), "name") }

// Node returns the root element of the table part.
func (t *Table) Node() markup.Node { return t.x.root() }

func (t *Table) columnNodes() []markup.Node {
	var out []markup.Node
	for n := range t.x.root().Child(nsMain, "tableColumns").Elements() {
		if n.Is(nsMain, "tableColumn") {
			out = append(out, n)
		}
	}
	return out
}

// Columns returns the columns from the left.
func (t *Table) Columns() []TableColumn {
	var out []TableColumn
	for _, n := range t.columnNodes() {
		out = append(out, TableColumn{Name: decodeText(attr(n, "name")),
			TotalsFunction: attr(n, "totalsRowFunction"), TotalsLabel: attr(n, "totalsRowLabel"),
			Formula: shownText(textOf(n.Child(nsMain, "calculatedColumnFormula")))})
	}
	return out
}

// tableIdentity reads the names and highest id of the tables of the workbook,
// leaving one out.
func (w *Workbook) tableIdentity(except *xpart) (names []string, maxID int) {
	for p := range w.pkg.Parts() {
		if p.ContentType() != ctTable {
			continue
		}
		x, err := w.xml(p)
		if err != nil {
			continue
		}
		maxID = max(maxID, attrInt(x.root(), "id", 0))
		if except == nil || except.part != p {
			names = append(names, attr(x.root(), "name"), attr(x.root(), "displayName"))
		}
	}
	return names, maxID
}

func (w *Workbook) checkTableName(name string, except *xpart) error {
	if !validName(name) {
		return invalid("xlsx.invalid-name", "not a valid table name: "+strconv.Quote(name))
	}
	names, _ := w.tableIdentity(except)
	for _, n := range w.Names() {
		if n.Sheet == "" {
			names = append(names, n.Name)
		}
	}
	for _, n := range names {
		if strings.EqualFold(n, name) {
			return invalid("xlsx.invalid-name", "the name is in use: "+name)
		}
	}
	return nil
}

// headers makes the header cells of the columns of g name them, and returns
// the names: a text cell keeps its text, anything else is replaced, and no two
// are alike.
func (s *Sheet) headers(g Range, write bool, keep []string) ([]string, error) {
	var names []string
	used, given := map[string]bool{}, map[string]bool{}
	held := func(i int) string {
		if write {
			return Cell{s: s, ref: Ref{g.From.Row, g.From.Column + i}}.DisplayText()
		}
		if i < len(keep) {
			return keep[i]
		}
		return ""
	}
	for i := range g.To.Column - g.From.Column + 1 {
		given[strings.ToLower(held(i))] = true
	}
	next := 1
	for i := range g.To.Column - g.From.Column + 1 {
		c := Cell{s: s, ref: Ref{g.From.Row, g.From.Column + i}}
		name := held(i)
		base := name
		if base == "" {
			// The first free number, as Excel counts.
			for given["column"+strconv.Itoa(next)] || used["column"+strconv.Itoa(next)] {
				next++
			}
			base = "Column"
			name = "Column" + strconv.Itoa(next)
		}
		if utf8.RuneCountInString(name) > 255 {
			return nil, invalid("xlsx.table-header", "a column name has at most 255 characters")
		}
		for n := 2; used[strings.ToLower(name)]; n++ {
			name = base + strconv.Itoa(n)
		}
		used[strings.ToLower(name)] = true
		names = append(names, name)
		if write {
			if v := c.Value(); v.Type != String || v.Text != name {
				if err := c.SetString(name); err != nil {
					return nil, err
				}
			}
		}
	}
	return names, nil
}

func (s *Sheet) checkTableRange(g Range, header int, except *Table) error {
	if !g.Valid() || g.To.Row-g.From.Row < header {
		return invalid("xlsx.invalid-range", "a table needs a row of data below its header")
	}
	for _, t := range s.Tables() {
		if (except == nil || t != except) && t.Range().Overlaps(g) {
			return invalid("xlsx.overlap", "the range overlaps the table "+t.Name())
		}
	}
	for _, m := range s.MergedCells() {
		if m.Overlaps(g) {
			return invalid("xlsx.overlap", "a table cannot hold merged cells")
		}
	}
	return nil
}

// AddTable makes a table of a range. With a header row, its cells give the
// column names, and those without text are written. A table filters its own
// rows and may not lie over the sheet's filter ([Sheet.SetAutoFilter]): one it
// overlaps is removed, as Excel does.
func (s *Sheet) AddTable(name string, g Range, o TableOptions) (*Table, error) {
	if err := s.Load(); err != nil {
		return nil, err
	}
	header := 1
	if o.NoHeader {
		header = 0
	}
	if err := s.checkTableRange(g, header, nil); err != nil {
		return nil, err
	}
	if err := s.wb.checkTableName(name, nil); err != nil {
		return nil, err
	}
	names, err := s.headers(g, !o.NoHeader, nil)
	if err != nil {
		return nil, err
	}
	_, id := s.wb.tableIdentity(nil)
	id++
	root := el("table").num("id", id).set("name", name).set("displayName", name).set("ref", g.stored())
	if o.NoHeader {
		root.num("headerRowCount", 0)
	}
	root.set("totalsRowShown", "0")
	if !o.NoHeader {
		root.add(el("autoFilter", "ref", g.stored()))
	}
	columns := el("tableColumns").num("count", len(names))
	for i, n := range names {
		columns.add(el("tableColumn").num("id", i+1).set("name", encodeText(n)))
	}
	style := o.Style
	if style == "" {
		style = "TableStyleMedium2"
	}
	root.add(columns, el("tableStyleInfo", "name", style, "showFirstColumn", "0", "showLastColumn", "0",
		"showRowStripes", "1", "showColumnStripes", "0"))
	space := s.wb.space()
	part, err := s.wb.newPart("tables/table#", ".xml", ctTable, root.document("", space))
	if err != nil {
		return nil, err
	}
	rels, err := s.part.Relationships()
	if err != nil {
		return nil, err
	}
	rel := rels.Add(relType(s.wb.pkg, relTable), part)
	prefix := relPrefix(s.frame.Root(), s.wb.pkg.Strict())
	if err := s.addListed("tableParts", false, el("tablePart", prefix+":id", rel.ID)); err != nil {
		return nil, err
	}
	if f, ok := s.AutoFilter(); ok && f.Overlaps(g) {
		s.RemoveAutoFilter()
	}
	s.countTableParts()
	x, err := s.wb.xml(part)
	if err != nil {
		return nil, err
	}
	t := &Table{s, x, rel.ID}
	s.tables = append(s.tables, t)
	s.wb.stale()
	return t, nil
}

func (s *Sheet) countTableParts() {
	if l := s.frame.Root().Child(nsMain, "tableParts"); !l.IsZero() {
		n := 0
		for range l.Elements() {
			n++
		}
		l.SetAttr("", "count", strconv.Itoa(n))
	}
}

// Rename changes the name of the table, and with it the structured references
// that use it.
func (t *Table) Rename(name string) error {
	w := t.s.wb
	if err := w.checkTableName(name, t.x); err != nil {
		return err
	}
	old := t.Name()
	if name == old {
		return nil
	}
	sheets := w.loadAll()
	t.rewrite(sheets, func(bool, int) calc.Edit { return calc.RenameTable{From: old, To: name} })
	setAttr(t.x.root(), "name", name)
	setAttr(t.x.root(), "displayName", name)
	t.x.touch()
	for _, x := range w.partsOfType(ctPivotCache) {
		src := x.root().Child(nsMain, "cacheSource").Child(nsMain, "worksheetSource")
		if strings.EqualFold(attr(src, "name"), old) {
			setAttr(src, "name", name)
			x.touch()
		}
	}
	w.stale()
	return nil
}

// rewrite passes every formula of the workbook through an edit of the table.
// edit is told whether the formula sits in the table, so that references
// without its name are about it, and in which row.
func (t *Table) rewrite(sheets []*Sheet, edit func(inside bool, row int) calc.Edit) {
	g, host := t.Range(), t.s.name
	// Cells of a shared formula may read differently afterwards.
	for _, o := range sheets {
		groups := map[int32]bool{}
		for si, a := range o.anchors {
			if strings.Contains(a.text, "[") {
				groups[si] = true
			}
		}
		if err := o.unshare(groups); err != nil {
			o.defect("xlsx.references-not-adjusted", diag.Dropped, err.Error(), Ref{})
		}
	}
	t.s.wb.rewriteFormulas(sheets, true, func(text, sheet string, at Ref) (string, bool) {
		return adjustFormula(text, sheet, edit(sheet == host && g.Contains(at), at.Row))
	})
}

func (t *Table) columnNames() []string {
	var out []string
	for _, n := range t.columnNodes() {
		out = append(out, decodeText(attr(n, "name")))
	}
	return out
}

// dropColumns turns the references to columns that are about to go into
// #REF!.
func (t *Table) dropColumns(sheets []*Sheet, gone []string) {
	if len(gone) == 0 {
		return
	}
	name, columns := t.Name(), t.columnNames()
	t.rewrite(sheets, func(inside bool, _ int) calc.Edit {
		return calc.DeleteTableColumns{Table: name, Columns: columns, Deleted: gone, Inside: inside}
	})
}

// dropColumnRefs does so for the tables that a deletion of rows or columns
// takes columns from.
func (s *Sheet) dropColumnRefs(sheets []*Sheet, e shift) {
	if e.count >= 0 {
		return
	}
	for _, t := range s.Tables() {
		g := t.Range()
		if _, ok := e.apply(g); !ok {
			t.dropColumns(sheets, t.columnNames())
			continue
		}
		if e.rows {
			continue
		}
		var gone []string
		for i, name := range t.columnNames() {
			if _, ok := e.position(g.From.Column + i); !ok {
				gone = append(gone, name)
			}
		}
		t.dropColumns(sheets, gone)
	}
}

func (t *Table) calcTable() calc.Table {
	g := t.Range()
	return calc.Table{Name: t.Name(), Range: calc.Area{Sheet: t.s.name, Row1: g.From.Row, Column1: g.From.Column,
		Row2: g.To.Row, Column2: g.To.Column}, HeaderRows: min(t.HeaderRows(), 1), TotalsRows: min(t.TotalsRows(), 1),
		Columns: t.columnNames()}
}

// tableNameAt returns the name of the table a cell lies in, or "".
func (s *Sheet) tableNameAt(at Ref) string {
	for _, t := range s.Tables() {
		if t.Range().Contains(at) {
			return t.Name()
		}
	}
	return ""
}

// headerAt returns the table whose header row holds a cell, and the position
// of the cell's column in it, or nil.
func (s *Sheet) headerAt(at Ref) (*Table, int) {
	if len(s.Tables()) == 0 {
		return nil, 0
	}
	for _, t := range s.tables {
		g := t.Range()
		if t.HeaderRows() > 0 && at.Row == g.From.Row && at.Column >= g.From.Column && at.Column <= g.To.Column {
			return t, at.Column - g.From.Column
		}
	}
	return nil, 0
}

// repairTableHeaders writes the header cells a table needs: Excel refuses a
// workbook in which one does not hold the name of its column.
func (s *Sheet) repairTableHeaders() error {
	if s.frame.Root().Child(nsMain, "tableParts").IsZero() {
		return nil
	}
	for _, t := range s.Tables() {
		if t.HeaderRows() == 0 {
			continue
		}
		g := t.Range()
		for i, name := range t.columnNames() {
			c := Cell{s: s, ref: Ref{g.From.Row, g.From.Column + i}}
			if name == "" || !g.Contains(c.ref) || !c.ref.Valid() {
				continue
			}
			_, formula := c.Formula()
			v := c.Value()
			if !formula && v.Type == String && strings.EqualFold(oneNewline(v.Text), oneNewline(name)) {
				continue
			}
			id, err := s.wb.addShared(pooled{text: name})
			if err != nil {
				return err
			}
			if err := c.put(kShared, id); err != nil {
				return err
			}
			s.defect("xlsx.table-header", diag.Repaired, "the header cell of a table did not hold the name of its column", c.ref)
		}
	}
	return nil
}

func oneNewline(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// renameColumn gives a column another name, in the table and in the
// references to it. It does not write the header cell.
func (t *Table) renameColumn(i int, name string) {
	nodes := t.columnNodes()
	if i >= len(nodes) {
		return
	}
	old := decodeText(attr(nodes[i], "name"))
	if old == name {
		return
	}
	w, table := t.s.wb, t.Name()
	sheets := w.loadAll()
	t.rewrite(sheets, func(inside bool, _ int) calc.Edit {
		return calc.RenameTableColumn{Table: table, From: old, To: name, Inside: inside}
	})
	setAttr(nodes[i], "name", encodeText(name))
	t.x.touch()
	w.stale()
}

// checkHeader refuses a header text that is empty or names another column.
func (t *Table) checkHeader(i int, name string) error {
	if name == "" {
		return invalid("xlsx.table-header", "a column of a table needs a name")
	}
	for j, other := range t.columnNames() {
		if j != i && strings.EqualFold(other, name) {
			return invalid("xlsx.table-header", "the table "+t.Name()+" already has a column "+strconv.Quote(name))
		}
	}
	return nil
}

// SetStyle gives the table a table style, or with "" none.
func (t *Table) SetStyle(name string) error {
	info, err := ensure(t.x.root(), []string{"autoFilter", "sortState", "tableColumns", "tableStyleInfo", "extLst"}, "tableStyleInfo")
	if err != nil {
		return err
	}
	setAttr(info, "name", name)
	if _, ok := info.Attr("", "showRowStripes"); !ok {
		setAttr(info, "showRowStripes", "1")
	}
	t.x.touch()
	return nil
}

// Resize changes the range of the table, whose top row stays where it is.
// Columns are added or removed at the right.
func (t *Table) Resize(g Range) error {
	old := t.Range()
	if g.From != old.From {
		return invalid("xlsx.invalid-range", "a table keeps its top left cell")
	}
	if err := t.s.checkTableRange(g, t.HeaderRows()+t.TotalsRows(), t); err != nil {
		return err
	}
	var keep []string
	for _, c := range t.Columns() {
		keep = append(keep, c.Name)
	}
	width := g.To.Column - g.From.Column + 1
	for i := len(keep); i < width; i++ {
		name := ""
		if t.HeaderRows() > 0 {
			name = (Cell{s: t.s, ref: Ref{g.From.Row, g.From.Column + i}}).DisplayText()
		}
		keep = append(keep, name)
	}
	names, err := t.s.headers(g, false, keep[:width])
	if err != nil {
		return err
	}
	if t.HeaderRows() > 0 {
		for i, name := range names {
			c := Cell{s: t.s, ref: Ref{g.From.Row, g.From.Column + i}}
			if v := c.Value(); v.Type != String || v.Text != name {
				if err := c.SetString(name); err != nil {
					return err
				}
			}
		}
	}
	if width < len(t.columnNodes()) {
		t.dropColumns(t.s.wb.loadAll(), t.columnNames()[width:])
	}
	if err := t.setColumns(names); err != nil {
		return err
	}
	t.setRange(g)
	t.s.wb.stale()
	return nil
}

// setColumns adds or removes columns at the right so that there are
// len(names).
func (t *Table) setColumns(names []string) error {
	cols := t.columnNodes()
	list := t.x.root().Child(nsMain, "tableColumns")
	next := 1
	for _, n := range cols {
		next = max(next, attrInt(n, "id", 0)+1)
	}
	for i := len(cols); i < len(names); i++ {
		if _, err := appendElem(list, el("tableColumn").num("id", next).set("name", encodeText(names[i]))); err != nil {
			return err
		}
		next++
	}
	for i := len(names); i < len(cols); i++ {
		cols[i].Remove()
	}
	list.SetAttr("", "count", strconv.Itoa(len(names)))
	t.x.touch()
	return nil
}

// setRange records a new range on the table and its filter.
func (t *Table) setRange(g Range) {
	root := t.x.root()
	setAttr(root, "ref", g.stored())
	if f := root.Child(nsMain, "autoFilter"); !f.IsZero() {
		filter := g
		filter.To.Row -= t.TotalsRows()
		setAttr(f, "ref", filter.stored())
	}
	t.x.touch()
}

// Remove turns the table back into ordinary cells. Structured references to
// it become references to the cells.
func (t *Table) Remove() error {
	sheets := t.s.wb.loadAll()
	table := t.calcTable()
	t.rewrite(sheets, func(inside bool, row int) calc.Edit {
		return calc.ConvertTable{Table: table, Row: row, Inside: inside}
	})
	return t.remove()
}

func (t *Table) remove() error {
	s := t.s
	for _, n := range s.listed("tableParts", "tablePart") {
		if id, _ := n.Attr(nsRel, "id"); id == t.relID {
			s.removeListed(n)
		}
	}
	s.countTableParts()
	rels, err := s.part.Relationships()
	if err != nil {
		return err
	}
	rels.Remove(t.relID)
	s.wb.removeTree(t.x.part)
	s.tables = slices.DeleteFunc(s.tables, func(o *Table) bool { return o == t })
	s.wb.stale()
	return nil
}
