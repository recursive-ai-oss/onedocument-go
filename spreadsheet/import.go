package spreadsheet

import (
	"bytes"
	"context"
	"maps"
	"path"
	"path/filepath"
	"recursiveai.org/go/onedocument/internal/stop"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/opc"
)

const (
	relExternalLink     = nsRel + "/externalLink"
	relExternalLinkPath = nsRel + "/externalLinkPath"
	ctExternalLink      = ctPrefix + "externalLink+xml"

	// The distance between the two date systems (ECMA-376 Part 1, 18.17.4.1).
	dateSystemDays = 1462

	// Bounds on the values an external link keeps of the cells that copied
	// formulas read.
	maxCachedArea  = 4096
	maxCachedCells = 100_000
)

// ImportOptions chooses how [Workbook.ImportSheet] copies a sheet. The zero
// value keeps the sheet's name, or "Name (2)" and so on where that is taken.
type ImportOptions struct {
	// Name is the name of the copy.
	Name string
	// LinkTarget is the address under which formulas of the copy refer to the
	// workbook they came from; by default the name of the file it was opened
	// from, or "Source.xlsx".
	LinkTarget string
}

// ImportReport says what copying a sheet to another workbook could not do.
type ImportReport struct {
	// Problems lists what is broken in the result or in the source and needs a
	// look: "merge.formula-unreadable", "merge.references-left",
	// "merge.name-conflict" and "merge.sheet-part-not-copied".
	Problems []diag.Defect
	// Losses lists what the copy holds differently from the source, or not at
	// all.
	Losses []diag.Loss
}

// sheetImport is one sheet on its way from a workbook to another.
type sheetImport struct {
	stop     *stop.Check // nil when the import cannot be cancelled
	dst, src *Workbook
	from     *Sheet
	to       *Sheet
	name     string
	// plain reports that the two style sheets are the same.
	plain  bool
	report ImportReport
	losses diag.LossReport
	seen   map[string]bool

	// What the formulas of the sheet use, found before any is rewritten.
	names      []DefinedName // of the source, in the order found
	nameSeen   map[string]bool
	books      []int // numbers of the source's own external links
	unsent     bool  // a formula of the copy refers to a sheet left behind
	edits      []calc.Edit
	styles     map[uint32]uint32
	dxfs       map[int]int
	strings    map[uint64]uint64
	parts      map[*opc.Part]*opc.Part
	book       string // the number of the link to the source
	remembered map[string]map[Ref]bool
	sheetNames []string // the sheets read from the source, in the order found
	cached     int
}

func (m *sheetImport) problem(code, msg string) {
	if !m.seen[code] {
		m.seen[code] = true
		m.report.Problems = append(m.report.Problems, diag.Defect{Code: "merge." + code, Severity: diag.Dropped,
			Message: msg, Location: diag.Location{Sheet: m.name}})
	}
}

func (m *sheetImport) lose(code string, kind diag.LossKind, msg string) {
	m.losses.Add("merge."+code, kind, diag.Location{Sheet: m.name}, msg)
}

// ImportSheet copies a worksheet of another workbook to the end of this one:
// its cells with their cached values, formulas and styles, row and column
// settings, merged cells, tables, conditional formats, validations, comments,
// drawings, page setup and the names scoped to it, and the workbook's names
// that its formulas use. Styles are carried by value. Dates move by 1,462 days
// where the two workbooks count from different years. A reference to a sheet
// that stays behind becomes a reference to the source workbook (ECMA-376 Part
// 1, 18.14), with the values it read. Pivot tables and slicers are not copied.
// The source is not changed.
//
// A sheet of this workbook is copied as by [Workbook.CopySheet]. A sheet that
// is not a worksheet, and workbooks of different conformance classes, give
// [diag.ErrUnsupported].
func (w *Workbook) ImportSheet(src *Sheet, opts ImportOptions) (*Sheet, ImportReport, error) {
	return w.importSheet(src, opts, nil)
}

func (w *Workbook) importSheet(src *Sheet, opts ImportOptions, check *stop.Check) (*Sheet, ImportReport, error) {
	if src == nil {
		return nil, ImportReport{}, invalid("xlsx.no-sheet", "there is no such sheet")
	}
	name := opts.Name
	if name == "" {
		name = w.freeSheetName(src.name)
	}
	if src.wb == w {
		s, err := w.CopySheet(src, name)
		return s, ImportReport{}, err
	}
	if w.pkg.Strict() != src.wb.pkg.Strict() {
		return nil, ImportReport{}, diag.NewError(diag.ErrUnsupported, "merge.conformance-mismatch", diag.Location{},
			"sheets do not move between Strict and Transitional workbooks")
	}
	if err := src.Load(); err != nil {
		return nil, ImportReport{}, err
	}
	if err := w.checkSheetName(name, nil); err != nil {
		return nil, ImportReport{}, err
	}
	if err := src.wb.prepare(); err != nil {
		return nil, ImportReport{}, err
	}
	m := &sheetImport{dst: w, src: src.wb, from: src, name: name, seen: map[string]bool{}, nameSeen: map[string]bool{},
		styles: map[uint32]uint32{}, dxfs: map[int]int{}, strings: map[uint64]uint64{}, parts: map[*opc.Part]*opc.Part{},
		remembered: map[string]map[Ref]bool{}, stop: check}
	m.plain = sameParts(w.relatedPart(relStyles), src.wb.relatedPart(relStyles))
	err := m.run(opts)
	m.report.Losses = m.losses.Losses()
	return m.to, m.report, err
}

// MoveSheetFrom is [Workbook.ImportSheet] followed by the removal of the sheet
// from its workbook. Formulas left there that referred to it become #REF!, and
// are reported as "merge.references-left".
func (w *Workbook) MoveSheetFrom(src *Sheet, opts ImportOptions) (*Sheet, ImportReport, error) {
	if src == nil || src.wb == w {
		return nil, ImportReport{}, invalid("xlsx.no-sheet", "there is no such sheet in another workbook")
	}
	if src.wb.visibleBesides(src) == 0 {
		return nil, ImportReport{}, invalid("xlsx.no-visible-sheet", "a workbook needs a visible sheet")
	}
	s, report, err := w.ImportSheet(src, opts)
	if err != nil {
		return nil, report, err
	}
	if n := src.referencesToSheet(); n > 0 {
		report.Problems = append(report.Problems, diag.Defect{Code: "merge.references-left", Severity: diag.Dropped,
			Message:  strconv.Itoa(n) + " formulas left behind referred to the moved sheet",
			Location: diag.Location{Sheet: src.name}})
	}
	return s, report, src.wb.RemoveSheet(src)
}

// referencesToSheet counts the formulas and names outside the sheet that name
// it.
func (s *Sheet) referencesToSheet() int {
	n := 0
	edit := calc.RenameSheet{From: s.name, To: s.name + "_"}
	count := func(text, host string, _ Ref) (string, bool) {
		if _, changed := adjustFormula(text, host, edit); changed {
			n++
		}
		return text, false
	}
	others := slices.DeleteFunc(s.wb.loadAll(), func(o *Sheet) bool { return o == s })
	for _, o := range others {
		o.rewriteCells(true, count)
		o.rewriteRules(count)
	}
	for _, d := range s.wb.Names() {
		if d.Sheet != s.name {
			count(d.Formula, d.Sheet, Ref{})
		}
	}
	return n
}

// Split returns one new workbook for each worksheet, each made as by
// [Workbook.ImportSheet] with the styles, theme and date system of this one,
// and a report for each. Chart and macro sheets are left out. w is not changed.
func (w *Workbook) Split() ([]*Workbook, []ImportReport, error) {
	return w.SplitContext(context.Background())
}

// SplitContext is [Workbook.Split], abandoned with the error of ctx when ctx
// is done, without any pieces. w is not changed.
func (w *Workbook) SplitContext(ctx context.Context) ([]*Workbook, []ImportReport, error) {
	var pieces []*Workbook
	var reports []ImportReport
	check := stop.New(ctx)
	for s := range w.Sheets() {
		if err := check.Err(); err != nil {
			return nil, nil, err
		}
		if s.kind != Worksheet {
			continue
		}
		p, err := w.emptyCopy()
		if err != nil {
			return nil, nil, err
		}
		hold := p.sheets[0]
		temporary := "_"
		for strings.EqualFold(temporary, s.name) {
			temporary += "_"
		}
		if err := hold.SetName(temporary); err != nil {
			return nil, nil, err
		}
		copied, report, err := p.importSheet(s, ImportOptions{Name: s.name}, check)
		if err != nil {
			return nil, nil, err
		}
		if err := copied.SetVisibility(Visible); err != nil {
			return nil, nil, err
		}
		if err := p.RemoveSheet(hold); err != nil {
			return nil, nil, err
		}
		pieces, reports = append(pieces, p), append(reports, report)
	}
	if err := check.Err(); err != nil {
		return nil, nil, err
	}
	return pieces, reports, nil
}

// emptyCopy returns a new workbook that looks as this one does.
func (w *Workbook) emptyCopy() (*Workbook, error) {
	p := New(WithLimits(w.lim))
	for _, typ := range []string{relStyles, relTheme} {
		from := w.relatedPart(typ)
		if from == nil {
			continue
		}
		data, err := from.Data()
		if err != nil {
			return nil, err
		}
		if typ == relStyles {
			// Formats added since the workbook was opened are in the tree.
			if s := w.Styles(); s.stored {
				data = s.x.doc.Bytes()
			}
		}
		to := p.relatedPart(typ)
		if to == nil {
			name := "styles"
			if typ == relTheme {
				name = "theme/theme#"
			}
			if to, err = p.newPart(name, ".xml", from.ContentType(), nil); err != nil {
				return nil, err
			}
			p.main().Add(relType(p.pkg, typ), to)
		}
		to.SetData(slices.Clone(data))
	}
	if w.dates != p.dates {
		if err := p.SetDateSystem(w.dates); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func sameParts(a, b *opc.Part) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, errX := a.Data()
	y, errY := b.Data()
	return errX == nil && errY == nil && bytes.Equal(x, y)
}

// freeSheetName is name, or "name (2)" and so on where a sheet has it.
func (w *Workbook) freeSheetName(name string) string {
	out := name
	for n := 2; w.Sheet(out) != nil; n++ {
		suffix := " (" + itoa(n) + ")"
		stem := []rune(name)
		for len(utf16.Encode(stem))+len(suffix) > 31 {
			stem = stem[:len(stem)-1]
		}
		out = string(stem) + suffix
	}
	return out
}

func (m *sheetImport) run(opts ImportOptions) error {
	doc, err := markup.Parse(slices.Clone(m.from.frame.Bytes()), markup.WithLimits(m.dst.lim))
	if err != nil {
		return err
	}
	for view := range doc.Root().Child(nsMain, "sheetViews").Elements() {
		view.RemoveAttr("", "tabSelected")
	}
	m.collect()

	part, err := m.dst.newPart("worksheets/sheet#", ".xml", ctWorksheet, nil)
	if err != nil {
		return err
	}
	m.parts[m.from.part] = part
	if err := m.copyRelated(m.from.part, part, doc); err != nil {
		return err
	}
	_, lastTable := m.dst.tableIdentity(nil)
	block := m.dst.nextShapeBlock()
	s, err := m.dst.attach(m.name, part)
	if err != nil {
		return err
	}
	m.to = s
	s.once.Do(func() {})
	s.frame, s.data = doc, m.from.data.clone()
	s.anchors, s.cols = maps.Clone(m.from.anchors), slices.Clone(m.from.cols)
	s.changed()
	if err := m.tables(lastTable); err != nil {
		return err
	}
	s.renumberNotes(block)
	if err := m.restyle(); err != nil {
		return err
	}
	if err := m.cellValues(); err != nil {
		return err
	}
	if err := m.formulas(opts); err != nil {
		return err
	}
	if m.from.state != Visible && m.dst.visibleBesides(s) > 0 {
		return s.SetVisibility(m.from.state)
	}
	return nil
}

// scan passes every formula of the sheet, as it stands in the source, to fn.
func (m *sheetImport) scan(fn rewriter) {
	m.from.rewriteCells(false, fn)
	m.from.rewriteRules(fn)
}

// collect finds the names, links and other sheets that the sheet's formulas
// use.
func (m *sheetImport) collect() {
	var queue []string
	var use func(text, host string, _ Ref) (string, bool)
	use = func(text, host string, _ Ref) (string, bool) {
		if text == "" {
			return text, false
		}
		f, err := calc.Parse(text)
		if err != nil {
			// A name may be a list of areas.
			if parts := splitList(text); len(parts) > 1 {
				for _, p := range parts {
					use(p, host, Ref{})
				}
				return text, false
			}
			m.problem("formula-unreadable", "a formula that cannot be read was copied as it is written")
			return text, false
		}
		for _, n := range f.Precedents() {
			var sheet calc.SheetSpec
			switch x := n.(type) {
			case *calc.RefNode:
				sheet = x.Sheet
			case *calc.NameNode:
				sheet = x.Sheet
				if sheet.Book == "" {
					queue = append(queue, x.Name)
				}
			}
			if k, err := strconv.Atoi(sheet.Book); err == nil && !slices.Contains(m.books, k) {
				m.books = append(m.books, k)
			}
		}
		return text, false
	}
	m.scan(use)
	for _, t := range m.from.Tables() {
		for _, c := range t.columnNodes() {
			for _, name := range []string{"calculatedColumnFormula", "totalsRowFormula"} {
				if n := c.Child(nsMain, name); !n.IsZero() {
					use(textOf(n), m.from.name, Ref{})
				}
			}
		}
	}
	for _, d := range m.src.Names() {
		if d.Sheet == m.from.name {
			m.names = append(m.names, d)
			use(d.Formula, d.Sheet, Ref{})
		}
	}
	// The workbook's names, and those they use in turn.
	for i := 0; i < len(queue); i++ {
		key := strings.ToLower(queue[i])
		if m.nameSeen[key] {
			continue
		}
		m.nameSeen[key] = true
		// The sheet's own name hides the workbook's.
		if d, ok := m.src.LookupName(queue[i], m.from.name); ok && d.Sheet != "" {
			continue
		}
		if d, ok := m.src.LookupName(queue[i], ""); ok && d.Sheet == "" {
			m.names = append(m.names, d)
			use(d.Formula, d.Sheet, Ref{})
		}
	}
}

// copyRelated gives the copy of a sheet's part its own copies of the parts the
// sheet uses, and takes out of the frame what names a part left behind.
func (m *sheetImport) copyRelated(from, to *opc.Part, frame *markup.Document) error {
	source, err := from.Relationships()
	if err != nil {
		return err
	}
	target, err := to.Relationships()
	if err != nil {
		return err
	}
	for rel := range source.All() {
		p := source.Part(rel)
		if p == nil {
			target.Set(rel)
			continue
		}
		kind := rel.Type[strings.LastIndexByte(rel.Type, '/')+1:]
		switch kind {
		case "drawing", "comments", "vmlDrawing", "table", "printerSettings", "image", "oleObject", "package", "control", "ctrlProp":
			c, err := m.copyPart(p)
			if err != nil {
				return err
			}
			keepID(target, rel, c)
		default:
			m.problem("sheet-part-not-copied", "a part of the sheet that belongs to its workbook, such as a pivot table, was not copied")
			var named []markup.Node
			for n := range frame.Root().Descendants() {
				if id, ok := n.Attr(nsRel, "id"); ok && id == rel.ID {
					named = append(named, n)
				}
			}
			for _, n := range named {
				parent := n.Parent()
				if err := n.Remove(); err != nil {
					return err
				}
				if parent != frame.Root() && parent.FirstElement().IsZero() {
					if err := parent.Remove(); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// keepID adds the relationship of the source, under its id, to a copy.
func keepID(to *opc.Relationships, rel opc.Relationship, target *opc.Part) {
	added := to.Add(rel.Type, target)
	to.Remove(added.ID)
	added.ID = rel.ID
	to.Set(added)
}

// copyPart copies a part of the source and what it refers to, each part once.
func (m *sheetImport) copyPart(first *opc.Part) (*opc.Part, error) {
	var queue []*opc.Part
	one := func(p *opc.Part) (*opc.Part, error) {
		if c := m.parts[p]; c != nil {
			return c, nil
		}
		data, err := p.Data()
		if err != nil {
			return nil, err
		}
		ext := path.Ext(p.Name())
		stem := strings.TrimRight(strings.TrimSuffix(p.Name(), ext), "0123456789")
		c, err := m.dst.newPart(stem+"#", ext, p.ContentType(), slices.Clone(data))
		if err != nil {
			return nil, err
		}
		m.parts[p] = c
		queue = append(queue, p)
		return c, nil
	}
	out, err := one(first)
	if err != nil {
		return nil, err
	}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		source, err := p.Relationships()
		if err != nil {
			return nil, err
		}
		target, err := m.parts[p].Relationships()
		if err != nil {
			return nil, err
		}
		for rel := range source.All() {
			t := source.Part(rel)
			if t == nil {
				target.Set(rel)
				continue
			}
			c, err := one(t)
			if err != nil {
				return nil, err
			}
			keepID(target, rel, c)
		}
	}
	return out, nil
}

// tables gives the copied tables ids and names that are free.
func (m *sheetImport) tables(lastTable int) error {
	for _, t := range m.to.Tables() {
		lastTable++
		base := t.Name()
		name := base
		for n := 2; m.dst.checkTableName(name, t.x) != nil; n++ {
			if n > 10_000 {
				return invalid("xlsx.table-name", "no free name for the table "+base)
			}
			name = base + "_" + itoa(n)
		}
		setAttr(t.x.root(), "id", itoa(lastTable))
		if name != base {
			setAttr(t.x.root(), "name", name)
			setAttr(t.x.root(), "displayName", name)
			m.edits = append(m.edits, calc.RenameTable{From: base, To: name})
			m.lose("table-renamed", diag.Approximated, "a table took a free name")
		}
		t.x.touch()
	}
	return nil
}

// cellStyle returns the number in the destination of a cell format of the
// source.
func (m *sheetImport) cellStyle(i int) (int, error) {
	if m.plain {
		return i, nil
	}
	if to, ok := m.styles[uint32(i)]; ok {
		return int(to), nil
	}
	from, to := m.src.Styles(), m.dst.Styles()
	st := from.Style(i)
	if st.Name != "" && !strings.EqualFold(st.Name, "Normal") &&
		!slices.ContainsFunc(to.NamedStyles(), func(n string) bool { return strings.EqualFold(n, st.Name) }) {
		named := st
		for k, n := range from.names {
			if n == st.Name && k < len(from.named) {
				named = from.style(from.named[k], "")
			}
		}
		if err := to.AddNamedStyle(st.Name, named); err != nil {
			return 0, err
		}
	}
	j, err := to.Add(st)
	if err != nil {
		return 0, err
	}
	m.styles[uint32(i)] = uint32(j)
	return j, nil
}

// restyle points the cells, rows, columns and rules of the copy to formats of
// the destination.
func (m *sheetImport) restyle() error {
	if m.plain {
		return nil
	}
	if a, b := m.src.relatedPart(relTheme), m.dst.relatedPart(relTheme); a != nil && !sameParts(a, b) {
		m.lose("theme", diag.Approximated, "theme colours and fonts are those of the destination's theme")
	}
	s := m.to
	for i := range s.data.rows {
		r := &s.data.rows[i]
		for j := range r.cells {
			if err := m.stop.Step(); err != nil {
				return err
			}
			to, err := m.cellStyle(int(r.cells[j].style))
			if err != nil {
				return err
			}
			r.cells[j].style = uint32(to)
		}
		if r.ext != nil && r.ext.customFormat {
			to, err := m.cellStyle(int(r.ext.style))
			if err != nil {
				return err
			}
			r.ext.style = uint32(to)
		}
	}
	for i := range s.cols {
		to, err := m.cellStyle(s.cols[i].style)
		if err != nil {
			return err
		}
		s.cols[i].style = to
	}
	// Differential formats, named by rules, filters and tables.
	restyle := func(root markup.Node) (bool, error) {
		changed := false
		nodes := []markup.Node{root}
		for n := range root.Descendants() {
			if n.Kind() == markup.ElementNode {
				nodes = append(nodes, n)
			}
		}
		for _, n := range nodes {
			var names []string
			for a := range n.Attrs() {
				if a.Name.Space == "" && (a.Name.Local == "dxfId" || strings.HasSuffix(a.Name.Local, "DxfId")) {
					names = append(names, a.Name.Local)
				}
			}
			for _, name := range names {
				i := attrInt(n, name, -1)
				j, known := m.dxfs[i]
				if !known {
					d, ok := m.src.Styles().Differential(i)
					if !ok {
						continue
					}
					var err error
					if j, err = m.dst.Styles().AddDifferential(d); err != nil {
						return false, err
					}
					m.dxfs[i] = j
				}
				setAttr(n, name, itoa(j))
				changed = true
			}
		}
		return changed, nil
	}
	if _, err := restyle(s.frame.Root()); err != nil {
		return err
	}
	for _, t := range s.Tables() {
		changed, err := restyle(t.x.root())
		if err != nil {
			return err
		}
		if changed {
			t.x.touch()
		}
	}
	return nil
}

// cellValues moves shared strings into the destination's table and dates into
// its date system.
func (m *sheetImport) cellValues() error {
	s := m.to
	var shift float64
	switch {
	case m.src.dates == m.dst.dates:
	case m.dst.dates == numfmt.Date1904:
		shift = -dateSystemDays
	default:
		shift = dateSystemDays
	}
	dated := map[uint32]bool{}
	strip := false
	for i := range s.data.rows {
		r := &s.data.rows[i]
		for j := range r.cells {
			if m.stop.Stopped() {
				return m.stop.Err()
			}
			c := &r.cells[j]
			switch {
			case c.kind == kShared:
				to, ok := m.strings[c.bits]
				if !ok {
					var err error
					if to, err = m.dst.addShared(m.src.strings().get(c.bits)); err != nil {
						return err
					}
					m.strings[c.bits] = to
				}
				c.bits = to
			case c.kind == kNumber && shift != 0:
				date, ok := dated[c.style]
				if !ok {
					k := m.dst.Styles().format(int(c.style)).Category()
					date = k == numfmt.CategoryDate || k == numfmt.CategoryDateTime
					dated[c.style] = date
				}
				if !date {
					continue
				}
				if v := c.number() + shift; v >= 0 {
					c.bits = float64bits(v)
					m.lose("date-system", diag.Approximated, "date serial numbers moved to the destination's date system")
				} else {
					m.lose("date-system", diag.Omitted, "a date is before the start of the destination's date system")
				}
			}
		}
		// Cell metadata stays with the workbook (ECMA-376 Part 1, 18.9).
		if r.ext != nil {
			for col, x := range r.ext.cells {
				for _, name := range []string{" cm=", " vm="} {
					if at := strings.Index(x.attrs, name); at >= 0 && at+len(name) < len(x.attrs) {
						quote := at + len(name)
						if end := strings.IndexByte(x.attrs[quote+1:], x.attrs[quote]); end >= 0 {
							x.attrs = x.attrs[:at] + x.attrs[quote+end+2:]
							r.ext.cells[col] = x
							strip = true
						}
					}
				}
			}
		}
	}
	if strip {
		m.lose("cell-metadata", diag.Omitted, "what the workbook keeps about cells, such as that a formula spills, was not copied")
	}
	return nil
}

// formulas rewrites the formulas of the copy for its new home, and defines the
// names they use.
func (m *sheetImport) formulas(opts ImportOptions) error {
	external := calc.Externalize{Keep: []string{m.from.name}, Books: map[string]string{}}
	// The links the destination has, then those the copy brings.
	links := m.dst.readLinks()
	next := len(links)
	target := opts.LinkTarget
	if target == "" {
		target = "Source.xlsx"
		if m.src.path != "" {
			target = filepath.Base(m.src.path)
		}
	}
	var carried []*opc.Part
	if len(m.books) > 0 {
		slices.Sort(m.books)
		for _, l := range m.src.readLinks() {
			if slices.Contains(m.books, l.Index) && l.part != nil {
				c, err := m.copyPart(l.part.part)
				if err != nil {
					return err
				}
				carried = append(carried, c)
				next++
				external.Books[itoa(l.Index)] = itoa(next)
			}
		}
	}
	// The link to the source, added only if a formula turns out to need it.
	var own *link
	for _, l := range links {
		if l.Target == target {
			own = l
			break
		}
	}
	if own != nil {
		external.Book = itoa(own.Index)
	} else {
		external.Book = itoa(next + 1)
	}
	m.book = external.Book

	edits := []calc.Edit{external}
	if m.name != m.from.name {
		edits = append(edits, calc.RenameSheet{From: m.from.name, To: m.name})
	}
	edits = append(edits, m.edits...)
	rewrite := func(text, host string, at Ref) (string, bool) {
		changed := false
		for i, e := range edits {
			to, c := adjustFormula(text, host, e)
			text, changed = to, changed || c
			if i == 0 {
				m.remember(text)
			}
		}
		return text, changed
	}
	s := m.to
	s.rewriteCells(false, rewrite)
	s.rewriteRules(rewrite)
	for _, t := range s.Tables() {
		changed := false
		for _, c := range t.columnNodes() {
			for _, name := range []string{"calculatedColumnFormula", "totalsRowFormula"} {
				changed = rewriteElement(c.Child(nsMain, name), s.name, Ref{}, rewrite) || changed
			}
		}
		if changed {
			t.x.touch()
		}
	}
	for _, p := range m.parts {
		if p.ContentType() != ctChart {
			continue
		}
		x, err := m.dst.xml(p)
		if err != nil {
			return err
		}
		changed := false
		for n := range x.root().Descendants() {
			if n.Is(nsChart, "f") {
				changed = rewriteElement(n, "", Ref{}, rewrite) || changed
			}
		}
		if changed {
			x.touch()
		}
	}
	for _, d := range m.names {
		local := d.Sheet != ""
		if local {
			d.Sheet = m.name
		}
		d.Formula, _ = rewrite(d.Formula, d.Sheet, Ref{})
		if old, ok := m.dst.LookupName(d.Name, d.Sheet); ok && old.Sheet == d.Sheet {
			if old.Formula != d.Formula {
				m.problem("name-conflict", "the workbook has another name "+d.Name+", which the copy now uses")
			}
			continue
		}
		if err := m.dst.DefineName(d); err != nil {
			m.problem("name-conflict", "the name "+d.Name+" could not be defined")
		}
	}

	for _, p := range carried {
		if err := m.listLink(p); err != nil {
			return err
		}
	}
	if m.unsent {
		if err := m.writeLink(own, target); err != nil {
			return err
		}
		m.lose("external-references", diag.Approximated, "references to sheets left behind are links to the source workbook")
	}
	return nil
}

// remember notes that an externalized formula refers to the source, and which
// cells of it the formula reads.
func (m *sheetImport) remember(text string) {
	if !strings.Contains(text, "["+m.book+"]") {
		return
	}
	f, err := calc.Parse(text)
	if err != nil {
		return
	}
	for _, n := range f.Precedents() {
		if x, ok := n.(*calc.NameNode); ok && x.Sheet.Book == m.book {
			m.unsent = true
		}
		r, ok := n.(*calc.RefNode)
		if !ok || r.Sheet.Book != m.book {
			continue
		}
		first := m.src.Sheet(r.Sheet.First)
		last := first
		if r.Sheet.Last != "" {
			last = m.src.Sheet(r.Sheet.Last)
		}
		i, j := slices.Index(m.src.sheets, first), slices.Index(m.src.sheets, last)
		if i < 0 || j < 0 {
			continue
		}
		m.unsent = true
		for _, sheet := range m.src.sheets[min(i, j) : max(i, j)+1] {
			m.rememberArea(sheet, r)
		}
	}
}

func (m *sheetImport) rememberArea(s *Sheet, r *calc.RefNode) {
	if m.remembered[s.name] == nil {
		m.remembered[s.name] = map[Ref]bool{}
		m.sheetNames = append(m.sheetNames, s.name)
	}
	used, ok := s.Dimension()
	if !ok {
		return
	}
	from, to := Ref{r.From.Row, r.From.Column}, Ref{r.To.Row, r.To.Column}
	switch r.Shape {
	case calc.RefCell:
		to = from
	case calc.RefRows:
		from.Column, to.Column = used.From.Column, used.To.Column
	case calc.RefColumns:
		from.Row, to.Row = used.From.Row, used.To.Row
	}
	if max(from.Column, used.From.Column) > min(to.Column, used.To.Column) {
		return
	}
	area := 0
	for row := max(from.Row, used.From.Row); row <= min(to.Row, used.To.Row); row++ {
		for col := max(from.Column, used.From.Column); col <= min(to.Column, used.To.Column); col++ {
			if area++; area > maxCachedArea || m.cached >= maxCachedCells {
				return
			}
			at := Ref{row, col}
			if !m.remembered[s.name][at] {
				m.remembered[s.name][at] = true
				m.cached++
			}
		}
	}
}

// writeLink writes the link to the source workbook with the values the copy
// read, or adds them to the link the destination already has.
func (m *sheetImport) writeLink(old *link, target string) error {
	var names []string
	cached := map[string]map[Ref]calc.Value{}
	if old != nil && old.part != nil {
		names = old.Sheets
		for name, cells := range old.cache {
			cached[name] = maps.Clone(cells)
		}
	}
	for _, name := range m.sheetNames {
		key := strings.ToLower(name)
		if !slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) }) {
			names = append(names, name)
		}
		if cached[key] == nil {
			cached[key] = map[Ref]calc.Value{}
		}
		s := m.src.Sheet(name)
		for at := range m.remembered[name] {
			cached[key][at] = calcValue(s.CellAt(at.Row, at.Column).Value())
		}
	}

	sheetNames, data := el("sheetNames"), el("sheetDataSet")
	for i, name := range names {
		sheetNames.add(el("sheetName", "val", name))
		cells := cached[strings.ToLower(name)]
		refs := slices.SortedFunc(maps.Keys(cells), func(a, b Ref) int {
			if a.Row != b.Row {
				return a.Row - b.Row
			}
			return a.Column - b.Column
		})
		sheet := el("sheetData").num("sheetId", i)
		var row *elem
		at := 0
		for _, ref := range refs {
			v := cells[ref]
			var typ, text string
			switch v.Kind() {
			case calc.KindNumber:
				text = string(appendNumber(nil, v.Num()))
			case calc.KindBool:
				typ, text = "b", "0"
				if v.Bool() {
					text = "1"
				}
			case calc.KindText:
				typ, text = "str", encodeText(v.Str())
			case calc.KindError:
				typ, text = "e", v.Err().String()
			default:
				continue
			}
			if ref.Row != at {
				row, at = el("row").num("r", ref.Row), ref.Row
				sheet.add(row)
			}
			c := el("cell", "r", ref.String())
			if typ != "" {
				c.set("t", typ)
			}
			row.add(c.add(textElem("v", text)))
		}
		data.add(sheet)
	}

	var part *opc.Part
	if old != nil && old.part != nil {
		part = old.part.part
	} else {
		var err error
		if part, err = m.dst.newPart("externalLinks/externalLink#", ".xml", ctExternalLink, nil); err != nil {
			return err
		}
	}
	rels, err := part.Relationships()
	if err != nil {
		return err
	}
	id := ""
	for rel := range rels.All() {
		if rel.Target == target && rel.External {
			id = rel.ID
		}
	}
	if id == "" {
		id = rels.AddExternal(relType(m.dst.pkg, relExternalLinkPath), target).ID
	}
	space := m.dst.space()
	relSpace := nsRel
	if m.dst.pkg.Strict() {
		relSpace = strictRel
	}
	book := el("externalBook", "xmlns:r", relSpace, "r:id", id).add(sheetNames, data)
	part.SetData(el("externalLink").add(book).document("", space))
	if old != nil {
		return nil
	}
	return m.listLink(part)
}

// listLink lists a link part last among the workbook's external references.
func (m *sheetImport) listLink(part *opc.Part) error {
	rel := m.dst.main().Add(relType(m.dst.pkg, relExternalLink), part)
	root := m.dst.book.root()
	list, err := ensure(root, workbookOrder, "externalReferences")
	if err != nil {
		return err
	}
	if _, err := appendElem(list, el("externalReference").set(relPrefix(root, m.dst.pkg.Strict())+":id", rel.ID)); err != nil {
		return err
	}
	m.dst.book.touch()
	m.dst.stale()
	return nil
}
