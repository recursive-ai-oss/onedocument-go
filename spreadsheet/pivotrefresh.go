package spreadsheet

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Refreshing: a cache and every table that uses it are rebuilt together, all
// of it in memory first, so that a refresh that cannot finish changes nothing.

var (
	pivotTableOrder = strings.Fields("location pivotFields rowFields rowItems colFields colItems pageFields " +
		"dataFields formats conditionalFormats chartFormats pivotHierarchies pivotTableStyleInfo filters " +
		"rowHierarchiesUsage colHierarchiesUsage extLst")
	pivotCacheOrder = strings.Fields("cacheSource cacheFields cacheHierarchies kpis tupleCache calculatedItems " +
		"calculatedMembers dimensions measureGroups maps extLst")
)

// pvJob is one cache and the tables to be laid out from it.
type pvJob struct {
	def, records *xpart // records may be nil
	tables       []*pvPlan
	status       PivotStatus
	old, cache   *pvCache
	// reread takes the records from the source rather than from the cache.
	reread bool
	// dirty says the cache must be written though it was not read anew.
	dirty bool
}

type pvPlan struct {
	table *PivotTable
	def   *xpart
	model *pvTable
	view  *pvView
	// moved maps the old field indexes to the new ones.
	moved      []int
	gone       []string
	old, areas []Range // the cells the table had, and those it needs
	body       Range
	defects    []string
}

// pivotChange is what a change to tables does between reading the source and
// laying out.
type pivotChange struct {
	cache func(c *pvCache) error             // fields and groups
	table func(t *pvTable, c *pvCache) error // axes and options
	only  *opc.Part                          // the one table, or nil for all
}

func (w *Workbook) newPivotJob(def *xpart) (*pvJob, error) {
	j := &pvJob{def: def}
	rels, err := def.part.Relationships()
	if err != nil {
		return nil, err
	}
	if rel, ok := rels.First(relType(w.pkg, relPivotRecords)); ok {
		if part := rels.Part(rel); part != nil {
			if j.records, err = w.xml(part); err != nil {
				return nil, err
			}
		}
	}
	return j, nil
}

// pivotJobs gathers the tables of the workbook by their caches.
func (w *Workbook) pivotJobs() (jobs []*pvJob, err error) {
	byCache := map[*opc.Part]*pvJob{}
	for _, t := range w.PivotTables() {
		part := t.cachePart()
		x, err := w.xml(t.part)
		if err != nil {
			return nil, err
		}
		j := byCache[part]
		if j == nil {
			if part == nil {
				j = &pvJob{status: PivotNotSupported}
			} else {
				def, err := w.xml(part)
				if err != nil {
					return nil, err
				}
				if j, err = w.newPivotJob(def); err != nil {
					return nil, err
				}
				byCache[part] = j
			}
			jobs = append(jobs, j)
		}
		j.tables = append(j.tables, &pvPlan{table: t, def: x})
	}
	return jobs, nil
}

func (j *pvJob) recordsRoot() markup.Node {
	if j.records == nil {
		return markup.Node{}
	}
	return j.records.root()
}

// prepare works out the new cache and tables of a job without changing
// anything.
func (w *Workbook) preparePivots(j *pvJob, change pivotChange) error {
	if j.status != PivotRefreshed {
		return nil
	}
	root := j.def.root()
	old, err := w.loadCache(root, j.recordsRoot())
	if err != nil {
		return err
	}
	j.old = old
	for _, p := range j.tables {
		if p.model, err = loadPivotTable(p.def, old); err != nil {
			return err
		}
	}
	source := pivotSourceOf(root)
	_, external := root.Child(nsMain, "cacheSource").Child(nsMain, "worksheetSource").Attr(nsRel, "id")
	readable := source.Kind == "worksheet" && !external && root.Child(nsMain, "cacheHierarchies").IsZero()
	switch {
	case !j.reread && old.stored:
		if j.cache, err = w.loadCache(root, j.recordsRoot()); err != nil {
			return err
		}
	case !readable:
		j.status = PivotNotSupported
		return nil
	default:
		if j.cache, err = w.buildCache(source, old); err != nil {
			return err
		}
		if j.cache == nil {
			j.status = PivotSourceInvalid
			return nil
		}
		j.reread = true
	}
	c := j.cache
	if change.cache != nil {
		if err := change.cache(c); err != nil {
			return err
		}
	}
	if err := c.group(); err != nil {
		return err
	}
	for _, p := range j.tables {
		p.moved = make([]int, len(old.fields))
		for i, f := range old.fields {
			p.moved[i] = c.field(f.name)
		}
		p.gone = p.model.remap(old, c)
		if len(p.gone) > 0 {
			p.defects = append(p.defects, "xlsx.pivot-field-removed")
		}
		p.model.arrange(c)
		if change.table != nil && (change.only == nil || change.only == p.table.part) {
			if err := change.table(p.model, c); err != nil {
				return err
			}
		}
		m, err := newPivotModel(c, p.model)
		if err != nil {
			return err
		}
		if p.view, err = m.layout(); err != nil {
			return err
		}
		p.defects = append(p.defects, m.defects...)
		if err := p.place(); err != nil {
			return err
		}
	}
	// Fields whose items something refers to list them.
	for i, f := range c.fields {
		if !f.database {
			continue
		}
		listed := f.shared
		for _, v := range f.items {
			f.shared = f.shared || v.kind != pvNumber && v.kind != pvBlank
		}
		for _, p := range j.tables {
			f.shared = f.shared || p.model.onAxis(i) != "" || p.model.fields[i].listed
		}
		for k, o := range c.fields {
			f.shared = f.shared || o.group != nil && o.group.base == i && (k == i || o.group.by == "discrete" || !o.database)
		}
		f.shared = f.shared || slices.ContainsFunc(c.calcItems, func(it pvCalcItem) bool { return it.field == i })
		j.dirty = j.dirty || f.shared && !listed
	}
	return nil
}

// pageArea is where the page fields of a table stand above its body.
func pageArea(body Ref, rows, cols int) (Range, bool) {
	if rows == 0 {
		return Range{}, false
	}
	return Range{Ref{body.Row - rows - 1, body.Column}, Ref{body.Row - 2, body.Column + 3*cols - 2}}, true
}

func oldAreas(t *pvTable) []Range {
	areas := []Range{t.body}
	n := t.pageCount
	rows, cols := n, 1
	if t.wrap > 0 && n > 0 {
		per := min(t.wrap, n)
		rows, cols = per, (n+per-1)/per
		if t.overThenDown {
			rows, cols = cols, rows
		}
	}
	if g, ok := pageArea(t.body.From, rows, cols); ok && g.Valid() {
		areas = append(areas, g)
	}
	return areas
}

// place decides where the table goes: where it was, moved down when its page
// fields need the room.
func (p *pvPlan) place() error {
	p.old = oldAreas(p.model)
	v, top := p.view, p.model.body.From
	if v.pageRows > 0 && top.Row < v.pageRows+2 {
		top.Row = v.pageRows + 2
	}
	p.body = Range{top, Ref{top.Row + v.height - 1, top.Column + v.width - 1}}
	p.areas = []Range{p.body}
	if g, ok := pageArea(top, v.pageRows, v.pageCols); ok {
		p.areas = append(p.areas, g)
	}
	for _, g := range p.areas {
		if !g.Valid() {
			return &PivotOverlapError{Sheet: p.table.s.name, Table: p.model.name, Range: p.body}
		}
	}
	return nil
}

func inAreas(list []Range, at Ref) bool {
	return slices.ContainsFunc(list, func(g Range) bool { return g.Contains(at) })
}

// checkRoom makes sure that no table grows over something.
func (w *Workbook) checkRoom(jobs []*pvJob) error {
	var plans []*pvPlan
	for _, j := range jobs {
		if j.status == PivotRefreshed {
			plans = append(plans, j.tables...)
		}
	}
	planned := map[*opc.Part]bool{}
	for _, p := range plans {
		if p.table.part != nil {
			planned[p.table.part] = true
		}
	}
	for i, p := range plans {
		s := p.table.s
		if err := s.Load(); err != nil {
			return err
		}
		fail := func() error {
			g := p.body
			for _, a := range p.areas[1:] {
				g = Cells(Ref{min(g.From.Row, a.From.Row), min(g.From.Column, a.From.Column)},
					Ref{max(g.To.Row, a.To.Row), max(g.To.Column, a.To.Column)})
			}
			return &PivotOverlapError{Sheet: s.name, Table: p.model.name, Range: g}
		}
		// grows reports whether area g reaches into h outside what the table had.
		grows := func(g, h Range) bool {
			if !g.Overlaps(h) {
				return false
			}
			both := Range{Ref{max(g.From.Row, h.From.Row), max(g.From.Column, h.From.Column)},
				Ref{min(g.To.Row, h.To.Row), min(g.To.Column, h.To.Column)}}
			return !slices.ContainsFunc(p.old, func(o Range) bool { return o.Contains(both.From) && o.Contains(both.To) })
		}
		for _, g := range p.areas {
			first, _ := s.data.find(g.From.Row)
			for k := first; k < len(s.data.rows) && int(s.data.rows[k].num) <= g.To.Row; k++ {
				row := &s.data.rows[k]
				n, _ := row.find(g.From.Column)
				for ; n < len(row.cells) && int(row.cells[n].col) <= g.To.Column; n++ {
					at := Ref{int(row.num), int(row.cells[n].col)}
					if (row.cells[n].kind != kEmpty || row.formulaAt(n) != 0) && !inAreas(p.old, at) {
						return fail()
					}
				}
			}
			for _, h := range s.data.arrays {
				if grows(g, h) {
					return fail()
				}
			}
			for _, h := range s.MergedCells() {
				if grows(g, h) {
					return fail()
				}
			}
			for _, t := range s.Tables() {
				if g.Overlaps(t.Range()) {
					return fail()
				}
			}
			for _, o := range s.PivotTables() {
				if !planned[o.part] && o.part != p.table.part && g.Overlaps(o.Location()) {
					return fail()
				}
			}
			for _, o := range plans[:i] {
				if o.table.s == s && slices.ContainsFunc(o.areas, g.Overlaps) {
					return fail()
				}
			}
		}
	}
	return nil
}

// writeCells clears what the table showed and writes what it shows now.
func (p *pvPlan) writeCells() error {
	s, v := p.table.s, p.view
	written := map[Ref]pvCell{}
	for at, c := range v.cells {
		written[Ref{p.body.From.Row + at[0], p.body.From.Column + at[1]}] = c
	}
	for at, c := range v.pageCells {
		written[Ref{p.body.From.Row - v.pageRows - 1 + at[0], p.body.From.Column + at[1]}] = c
	}
	for _, g := range p.old {
		var clear []Ref
		first, _ := s.data.find(g.From.Row)
		for k := first; k < len(s.data.rows) && int(s.data.rows[k].num) <= g.To.Row; k++ {
			row := &s.data.rows[k]
			n, _ := row.find(g.From.Column)
			for ; n < len(row.cells) && int(row.cells[n].col) <= g.To.Column; n++ {
				at := Ref{int(row.num), int(row.cells[n].col)}
				if _, ok := written[at]; !ok {
					clear = append(clear, at)
				}
			}
		}
		for _, at := range clear {
			if err := (Cell{s: s, ref: at}).Clear(); err != nil {
				return err
			}
		}
	}
	order := make([]Ref, 0, len(written))
	for at := range written {
		order = append(order, at)
	}
	slices.SortFunc(order, func(a, b Ref) int {
		if a.Row != b.Row {
			return a.Row - b.Row
		}
		return a.Column - b.Column
	})
	type look struct {
		style, indent, format int
		code                  string
		old                   bool
	}
	looks := map[look]int{}
	styles := s.wb.Styles()
	for _, at := range order {
		pc, c := written[at], Cell{s: s, ref: at}
		var err error
		switch pc.value.kind {
		case pvNumber, pvDate:
			err = c.SetNumber(pc.value.num)
		case pvBool:
			err = c.SetBool(pc.value.num != 0)
		case pvError:
			if err = c.SetError(pc.value.text); err != nil {
				err = c.SetError("#VALUE!")
			}
		default:
			err = c.SetString(pc.value.text)
		}
		if err != nil {
			return err
		}
		if pc.value.kind == pvDate && pc.format == 0 {
			pc.format = 14
		}
		key := look{c.StyleIndex(), pc.indent, pc.format, pc.code, inAreas(p.old, at)}
		index, ok := looks[key]
		if !ok {
			st := c.Style()
			want := st
			want.Alignment.Indent = pc.indent
			switch {
			case pc.code != "":
				want.NumberFormat = pc.code
			case pc.format != 0:
				want.NumberFormat = styles.code(pc.format)
			case inAreas(p.old, at) && st.NumberFormat == styles.code(10):
				want.NumberFormat = ""
			}
			index = key.style
			if want != st {
				if index, err = styles.Add(want); err != nil {
					return err
				}
			}
			looks[key] = index
		}
		if index != key.style {
			if err := c.SetStyleIndex(index); err != nil {
				return err
			}
		}
	}
	return nil
}

// setFlagAttr writes a boolean attribute that differs from its default.
func setFlagAttr(n markup.Node, name string, value, def bool) {
	switch {
	case value == def:
		n.RemoveAttr("", name)
	case value:
		setAttr(n, name, "1")
	default:
		setAttr(n, name, "0")
	}
}

func setOrRemove(n markup.Node, name, value string) {
	if value == "" {
		n.RemoveAttr("", name)
		return
	}
	setAttr(n, name, value)
}

// replaceList puts e, or nothing, in the place of a child of root.
func replaceList(root markup.Node, order []string, name string, e *elem) error {
	if e == nil {
		removeChild(root, name)
		return nil
	}
	_, err := replaceChild(root, order, e)
	return err
}

// writeCache brings the definition and records of a cache up to date.
func (w *Workbook) writeCache(j *pvJob, cfg refreshConfig) error {
	root, c := j.def.root(), j.cache
	prefix := root.Prefix()
	var fields strings.Builder
	for i, f := range c.fields {
		n := f.node
		if n.IsZero() {
			e := el("cacheField", "name", f.name)
			number := 0
			if f.database && len(f.items) > 0 && !slices.ContainsFunc(f.items, func(v pvValue) bool { return v.kind != pvDate && v.kind != pvBlank }) {
				number = 14
			}
			e.num("numFmtId", number)
			if f.formula != "" {
				e.set("formula", f.formula)
			}
			if !f.database {
				e.set("databaseField", "0")
			}
			if f.database {
				e.add(c.sharedItems(f))
			}
			if f.group != nil {
				e.add(c.groupElem(f.group, i))
			}
			fields.WriteString(e.xml(prefix))
			continue
		}
		setAttr(n, "name", f.name)
		if f.formula != "" {
			setAttr(n, "formula", f.formula)
		}
		if f.database {
			x := c.sharedItems(f).xml(prefix)
			var err error
			if old := n.Child(nsMain, "sharedItems"); !old.IsZero() {
				_, err = old.ReplaceXML(x)
			} else {
				_, err = n.PrependXML(x)
			}
			if err != nil {
				return err
			}
		}
		group := n.Child(nsMain, "fieldGroup")
		var err error
		switch {
		case f.group == nil && group.IsZero():
		case f.group == nil && (!group.Child(nsMain, "rangePr").IsZero() || !group.Child(nsMain, "discretePr").IsZero()):
			err = group.Remove() // the field has been ungrouped
		case f.group == nil:
			// A field that only names the field grouping it further.
			if par := slices.IndexFunc(c.fields, func(o *pvField) bool { return o.group != nil && o.group.base == i }); par >= 0 {
				setAttr(group, "par", strconv.Itoa(par))
			} else {
				err = group.Remove()
			}
		case !group.IsZero():
			_, err = group.ReplaceXML(c.groupElem(f.group, i).xml(prefix))
		default:
			x := c.groupElem(f.group, i).xml(prefix)
			if shared := n.Child(nsMain, "sharedItems"); !shared.IsZero() {
				_, err = shared.InsertXMLAfter(x)
			} else {
				_, err = n.PrependXML(x)
			}
		}
		if err != nil {
			return err
		}
		fields.Write(n.XML())
	}
	list := el("cacheFields").num("count", len(c.fields))
	list.raw = fields.String()
	if err := replaceList(root, pivotCacheOrder, "cacheFields", list); err != nil {
		return err
	}
	var items *elem
	if len(c.calcItems) > 0 {
		items = el("calculatedItems").num("count", len(c.calcItems))
		for _, ci := range c.calcItems {
			if n := ci.node; !n.IsZero() {
				// The item and its field may have moved.
				if _, ok := n.Attr("", "field"); ok {
					setAttr(n, "field", strconv.Itoa(ci.field))
				}
				ref := n.Child(nsMain, "pivotArea").Child(nsMain, "references").Child(nsMain, "reference")
				setAttr(ref, "field", strconv.Itoa(ci.field))
				setAttr(ref.Child(nsMain, "x"), "v", strconv.Itoa(ci.item))
				items.raw += string(n.XML())
				continue
			}
			items.raw += el("calculatedItem").num("field", ci.field).set("formula", ci.formula).add(
				el("pivotArea").num("cacheIndex", 1).set("outline", "0").num("fieldPosition", 0).add(
					el("references", "count", "1").add(el("reference").num("field", ci.field).num("count", 1).add(
						el("x").num("v", ci.item))))).xml(prefix)
		}
	}
	if err := replaceList(root, pivotCacheOrder, "calculatedItems", items); err != nil {
		return err
	}
	root.RemoveAttr("", "invalid")
	if cfg.by != "" {
		setAttr(root, "refreshedBy", cfg.by)
	}
	if !cfg.at.IsZero() {
		y, m, d := cfg.at.Date()
		h, minute, sec := cfg.at.Clock()
		serial, ok := isoSerial(strings.Join([]string{pad(y, 4), "-", pad(int(m), 2), "-", pad(d, 2), "T", pad(h, 2), ":",
			pad(minute, 2), ":", pad(sec, 2)}, ""), w.DateSystem())
		if ok {
			setAttr(root, "refreshedDate", formatFloat(serial))
			root.RemoveAttr("", "refreshedDateIso")
		}
	}
	if attrBool(root, "saveData", true) {
		if err := w.writeRecords(j); err != nil {
			return err
		}
		setAttr(root, "recordCount", strconv.Itoa(c.records))
	}
	j.def.touch()
	return nil
}

func pad(v, width int) string {
	s := strconv.Itoa(v)
	for len(s) < width {
		s = "0" + s
	}
	return s
}

func (w *Workbook) writeRecords(j *pvJob) error {
	c := j.cache
	if j.records == nil {
		data := el("pivotCacheRecords").num("count", 0).document("", nsMain)
		part, err := w.newPart("pivotCache/pivotCacheRecords#", ".xml", ctPivotRecords, data)
		if err != nil {
			return err
		}
		rels, err := j.def.part.Relationships()
		if err != nil {
			return err
		}
		rel := rels.Add(relType(w.pkg, relPivotRecords), part)
		root := j.def.root()
		if err := root.SetAttr(nsRel, "id", rel.ID); err != nil {
			setAttrPrefixed(root, relPrefix(root, w.pkg.Strict()), "id", rel.ID)
		}
		if j.records, err = w.xml(part); err != nil {
			return err
		}
	}
	root := j.records.root()
	var old []markup.Node
	for n := range root.Elements() {
		if n.Is(nsMain, "r") {
			old = append(old, n)
		}
	}
	for i := len(old) - 1; i >= 0; i-- {
		if err := old[i].Remove(); err != nil {
			return err
		}
	}
	setAttr(root, "count", strconv.Itoa(c.records))
	if x := c.recordsXML(root.Prefix()); x != "" {
		var err error
		if ext := root.Child(nsMain, "extLst"); !ext.IsZero() {
			_, err = ext.InsertXMLBefore(x)
		} else {
			_, err = root.AppendXML(x)
		}
		if err != nil {
			return err
		}
	}
	j.records.touch()
	return nil
}

func setAttrPrefixed(n markup.Node, prefix, local, value string) {
	if uri, ok := n.LookupNamespace(prefix); ok {
		_ = n.SetAttr(uri, local, value)
	}
}

// writeTable brings a definition into line with its model and layout.
func (w *Workbook) writeTable(c *pvCache, p *pvPlan) error {
	t, v := p.model, p.view
	root := p.def.root()
	prefix := root.Prefix()
	location := root.Child(nsMain, "location")
	setAttr(location, "ref", p.body.stored())
	setAttr(location, "firstHeaderRow", strconv.Itoa(v.firstHeader))
	setAttr(location, "firstDataRow", strconv.Itoa(v.firstRow))
	setAttr(location, "firstDataCol", strconv.Itoa(v.firstCol))
	if v.pageRows > 0 {
		setAttr(location, "rowPageCount", strconv.Itoa(v.pageRows))
		setAttr(location, "colPageCount", strconv.Itoa(v.pageCols))
	} else {
		location.RemoveAttr("", "rowPageCount")
		location.RemoveAttr("", "colPageCount")
	}
	setFlagAttr(root, "dataOnRows", t.dataOnRows, false)
	setFlagAttr(root, "colGrandTotals", t.grandRow, true)
	setFlagAttr(root, "rowGrandTotals", t.grandCol, true)

	var fields strings.Builder
	for i := range t.fields {
		x, err := w.fieldXML(c, p, i, prefix)
		if err != nil {
			return err
		}
		fields.WriteString(x)
	}
	list := el("pivotFields").num("count", len(t.fields))
	list.raw = fields.String()
	if err := replaceList(root, pivotTableOrder, "pivotFields", list); err != nil {
		return err
	}
	axis := func(name string, fields []int) error {
		var e *elem
		if len(fields) > 0 {
			e = el(name).num("count", len(fields))
			for _, i := range fields {
				e.add(el("field").num("x", i))
			}
		}
		return replaceList(root, pivotTableOrder, name, e)
	}
	m := &pvModel{c: c, t: t}
	if err := axis("rowFields", t.rows); err != nil {
		return err
	}
	if err := replaceList(root, pivotTableOrder, "rowItems", m.lineItems("rowItems", v.rows)); err != nil {
		return err
	}
	if err := axis("colFields", t.cols); err != nil {
		return err
	}
	if err := replaceList(root, pivotTableOrder, "colItems", m.lineItems("colItems", v.cols)); err != nil {
		return err
	}
	var pages *elem
	if len(t.pages) > 0 {
		pages = el("pageFields").num("count", len(t.pages))
		var raw strings.Builder
		for _, page := range t.pages {
			item := -1
			if page.item != nil {
				item = slices.IndexFunc(t.fields[page.field].items, func(it pvItem) bool { return it.key == *page.item })
			}
			if n := page.node; !n.IsZero() {
				setAttr(n, "fld", strconv.Itoa(page.field))
				if item >= 0 {
					setAttr(n, "item", strconv.Itoa(item))
				} else {
					n.RemoveAttr("", "item")
				}
				raw.Write(n.XML())
				continue
			}
			e := el("pageField").num("fld", page.field)
			if item >= 0 {
				e.num("item", item)
			}
			raw.WriteString(e.num("hier", -1).xml(prefix))
		}
		pages.raw = raw.String()
	}
	if err := replaceList(root, pivotTableOrder, "pageFields", pages); err != nil {
		return err
	}
	data, err := dataFieldsElem(t, prefix)
	if err != nil {
		return err
	}
	if err := replaceList(root, pivotTableOrder, "dataFields", data); err != nil {
		return err
	}
	if err := writeFilters(root, t, prefix); err != nil {
		return err
	}
	remapAreas(root, p.moved)
	p.def.touch()
	return nil
}

// fieldXML renders pivot field i.
func (w *Workbook) fieldXML(c *pvCache, p *pvPlan, i int, prefix string) (string, error) {
	t, f := p.model, p.model.fields[i]
	n := f.node
	fresh := n.IsZero()
	if fresh {
		doc, err := markup.Parse(el("pivotField", "showAll", "0").document("", nsMain), markup.WithLimits(w.lim))
		if err != nil {
			return "", err
		}
		n = doc.Root()
	}
	setOrRemove(n, "axis", t.onAxis(i))
	setFlagAttr(n, "dataField", slices.ContainsFunc(t.data, func(d pvData) bool { return d.field == i }), false)
	setFlagAttr(n, "compact", f.compact, true)
	setFlagAttr(n, "outline", f.outline, true)
	setFlagAttr(n, "subtotalTop", f.top, true)
	setFlagAttr(n, "defaultSubtotal", f.defaultSubtotal, true)
	setFlagAttr(n, "multipleItemSelectionAllowed", f.multiple, false)
	for _, s := range subtotalAttrs {
		setFlagAttr(n, s.attr, slices.Contains(f.funcs, s.function), false)
	}
	switch {
	case f.sort == PivotAscending:
		setAttr(n, "sortType", "ascending")
	case f.sort == PivotDescending:
		setAttr(n, "sortType", "descending")
	default:
		n.RemoveAttr("", "sortType")
	}
	if c.fields[i].formula != "" {
		for _, name := range []string{"dragToRow", "dragToCol", "dragToPage"} {
			setAttr(n, name, "0")
		}
	}
	var items *elem
	if f.listed && (len(f.items) > 0 || t.onAxis(i) != "") {
		items = el("items")
		values := c.fields[i].layoutItems()
		at := map[pvValue]int{}
		for j := len(values) - 1; j >= 0; j-- {
			at[values[j].key()] = j
		}
		made := len(values)
		if c.fields[i].group == nil {
			made -= c.fields[i].made
		}
		for _, it := range f.items {
			e := el("item", it.attrs...)
			if at[it.key] >= made && !slices.Contains(it.attrs, "f") {
				e.set("f", "1")
			}
			e.flag("h", it.hidden)
			if it.collapsed {
				e.set("sd", "0")
			}
			items.add(e.num("x", at[it.key]))
		}
		totals := f.funcs
		if len(totals) == 0 && f.defaultSubtotal {
			totals = []PivotFunction{""}
		}
		for _, fn := range totals {
			items.add(el("item", "t", subtotalItem(fn)))
		}
		items.num("count", len(items.kids))
	}
	old := n.Child(nsMain, "items")
	var err error
	switch {
	case items == nil:
		if !old.IsZero() {
			err = old.Remove()
		}
	case !old.IsZero():
		_, err = old.ReplaceXML(items.xml(n.Prefix()))
	default:
		_, err = n.PrependXML(items.xml(n.Prefix()))
	}
	if err != nil {
		return "", err
	}
	if f.changed {
		scope := n.Child(nsMain, "autoSortScope")
		if !scope.IsZero() {
			if err := scope.Remove(); err != nil {
				return "", err
			}
		}
		if f.sortData >= 0 {
			e := el("autoSortScope").add(el("pivotArea", "dataOnly", "0", "outline", "0", "fieldPosition", "0").add(
				el("references", "count", "1").add(el("reference").num("field", pivotValuesField).
					set("count", "1").set("selected", "0").add(el("x").num("v", f.sortData)))))
			x := e.xml(n.Prefix())
			if list := n.Child(nsMain, "items"); !list.IsZero() {
				_, err = list.InsertXMLAfter(x)
			} else {
				_, err = n.PrependXML(x)
			}
			if err != nil {
				return "", err
			}
		}
	}
	if !fresh {
		return string(n.XML()), nil
	}
	// A field made here was rendered in a document of its own.
	return plainElem(n).xml(prefix), nil
}

// plainElem copies an element this package made, to render it with the prefix
// of another document.
func plainElem(n markup.Node) *elem {
	out := el(n.LocalName())
	for a := range n.Attrs() {
		if a.Prefix == "" && a.Name.Local != "xmlns" {
			out.set(a.Name.Local, a.Value)
		}
	}
	for k := range n.Elements() {
		out.add(plainElem(k))
	}
	return out
}

func dataFieldsElem(t *pvTable, prefix string) (*elem, error) {
	if len(t.data) == 0 {
		return nil, nil
	}
	var raw strings.Builder
	for _, d := range t.data {
		e := el("dataField")
		x14 := !slices.Contains([]PivotShowAs{ShowNormal, ShowDifference, ShowPercent, ShowPercentDifference, ShowRunningTotal,
			ShowPercentOfRow, ShowPercentOfColumn, ShowPercentOfTotal, ShowIndex}, d.show)
		sum, as := string(d.function), string(d.show)
		if d.function == PivotSum {
			sum = ""
		}
		if x14 || d.show == ShowNormal {
			as = ""
		}
		if n := d.node; !n.IsZero() {
			setOrRemove(n, "name", d.name)
			setAttr(n, "fld", strconv.Itoa(d.field))
			setOrRemove(n, "subtotal", sum)
			setOrRemove(n, "showDataAs", as)
			if d.baseField >= 0 {
				setAttr(n, "baseField", strconv.Itoa(d.baseField))
			} else {
				n.RemoveAttr("", "baseField")
			}
			if d.baseItem != pivotNoBaseItem {
				setAttr(n, "baseItem", strconv.Itoa(d.baseItemIndex(t)))
			}
			if d.numFmt != 0 {
				setAttr(n, "numFmtId", strconv.Itoa(d.numFmt))
			} else {
				n.RemoveAttr("", "numFmtId")
			}
			if err := setShowAsExt(n, d.show, x14); err != nil {
				return nil, err
			}
			raw.Write(n.XML())
			continue
		}
		e.opt("name", d.name).num("fld", d.field).opt("subtotal", sum).opt("showDataAs", as)
		if d.baseField >= 0 {
			e.num("baseField", d.baseField)
		}
		if d.baseItem != pivotNoBaseItem {
			e.num("baseItem", d.baseItemIndex(t))
		}
		if d.numFmt != 0 {
			e.num("numFmtId", d.numFmt)
		}
		if x14 {
			e.add(el("extLst").add(showAsExt(d.show)))
		}
		raw.WriteString(e.xml(prefix))
	}
	out := el("dataFields").num("count", len(t.data))
	out.raw = raw.String()
	return out, nil
}

func showAsExt(show PivotShowAs) *elem {
	return el("ext", "uri", extPivotDataField).add(
		el("x14:dataField", "xmlns:x14", nsX14, "pivotShowAs", string(show)))
}

// setShowAsExt brings the extension of a stored data field into line.
func setShowAsExt(n markup.Node, show PivotShowAs, wanted bool) error {
	list := n.Child(nsMain, "extLst")
	for ext := range list.Elements() {
		field := ext.Child(nsX14, "dataField")
		if attr(field, "pivotShowAs") == "" {
			continue
		}
		if wanted {
			setAttr(field, "pivotShowAs", string(show))
			return nil
		}
		if err := ext.Remove(); err != nil {
			return err
		}
		if list.FirstElement().IsZero() {
			return list.Remove()
		}
		return nil
	}
	if !wanted {
		return nil
	}
	var err error
	if list.IsZero() {
		_, err = n.AppendXML(el("extLst").add(showAsExt(show)).xml(n.Prefix()))
	} else {
		_, err = list.AppendXML(showAsExt(show).xml(n.Prefix()))
	}
	return err
}

// baseItemIndex is the baseItem attribute: the named item's place now.
func (d *pvData) baseItemIndex(t *pvTable) int {
	if d.baseKey == nil || d.baseField < 0 {
		return d.baseItem
	}
	return max(0, slices.IndexFunc(t.fields[d.baseField].items, func(it pvItem) bool { return it.key == *d.baseKey }))
}

func writeFilters(root markup.Node, t *pvTable, prefix string) error {
	if len(t.filters) == 0 {
		removeChild(root, "filters")
		return nil
	}
	var raw strings.Builder
	for i, f := range t.filters {
		if n := f.node; !n.IsZero() {
			setAttr(n, "fld", strconv.Itoa(f.field))
			if _, ok := n.Attr("", "iMeasureFld"); ok {
				setAttr(n, "iMeasureFld", strconv.Itoa(f.data))
			}
			raw.Write(n.XML())
			continue
		}
		o := f.options
		top := o.Type == "count" || o.Type == "percent" || o.Type == "sum"
		e := el("filter").num("fld", f.field).set("type", o.Type).num("evalOrder", -1).num("id", i+1)
		if top || strings.HasPrefix(o.Type, "value") {
			e.num("iMeasureFld", f.data)
		}
		var test *elem
		if top {
			test = el("top10", "val", o.Value)
			if o.Bottom {
				test.set("top", "0")
			}
			test.flag("percent", o.Type == "percent")
		} else {
			e.opt("stringValue1", o.Value).opt("stringValue2", o.Value2)
			test = el("customFilters")
			value := o.Value
			switch {
			case o.Type == "captionBeginsWith" || o.Type == "captionNotBeginsWith":
				value += "*"
			case o.Type == "captionEndsWith" || o.Type == "captionNotEndsWith":
				value = "*" + value
			case o.Type == "captionContains" || o.Type == "captionNotContains":
				value = "*" + value + "*"
			}
			operator := ""
			switch {
			case strings.Contains(o.Type, "Not") && !strings.HasSuffix(o.Type, "NotBetween"):
				operator = "notEqual"
			case strings.HasSuffix(o.Type, "GreaterThan"):
				operator = "greaterThan"
			case strings.HasSuffix(o.Type, "GreaterThanOrEqual"):
				operator = "greaterThanOrEqual"
			case strings.HasSuffix(o.Type, "LessThan"):
				operator = "lessThan"
			case strings.HasSuffix(o.Type, "LessThanOrEqual"):
				operator = "lessThanOrEqual"
			}
			switch {
			case strings.HasSuffix(o.Type, "NotBetween"):
				test.add(el("customFilter", "operator", "lessThan", "val", value),
					el("customFilter", "operator", "greaterThan", "val", o.Value2))
			case strings.HasSuffix(o.Type, "Between"):
				test.set("and", "1").add(el("customFilter", "operator", "greaterThanOrEqual", "val", value),
					el("customFilter", "operator", "lessThanOrEqual", "val", o.Value2))
			default:
				test.add(el("customFilter").opt("operator", operator).set("val", value))
			}
		}
		e.add(el("autoFilter", "ref", "A1").add(el("filterColumn", "colId", "0").add(test)))
		raw.WriteString(e.xml(prefix))
	}
	out := el("filters").num("count", len(t.filters))
	out.raw = raw.String()
	return replaceList(root, pivotTableOrder, "filters", out)
}

// remapAreas renumbers the field indexes of formats after the cache's fields
// moved, and drops the formats of fields that are gone.
func remapAreas(root markup.Node, moved []int) {
	same := true
	for i, to := range moved {
		same = same && i == to
	}
	if same {
		return
	}
	for _, list := range []string{"formats", "conditionalFormats", "chartFormats"} {
		var drop []markup.Node
		for entry := range root.Child(nsMain, list).Elements() {
			for n := range entry.Descendants() {
				if !n.Is(nsMain, "reference") && !n.Is(nsMain, "pivotArea") {
					continue
				}
				old, err := strconv.ParseUint(attr(n, "field"), 10, 32)
				if err != nil || old >= uint64(len(moved)) {
					continue
				}
				if moved[old] < 0 {
					drop = append(drop, entry)
					break
				}
				setAttr(n, "field", strconv.Itoa(moved[old]))
			}
		}
		for _, n := range drop {
			n.Remove()
		}
		if len(drop) > 0 {
			holder := root.Child(nsMain, list)
			left := 0
			for range holder.Elements() {
				left++
			}
			if left == 0 {
				holder.Remove()
			} else {
				setAttr(holder, "count", strconv.Itoa(left))
			}
		}
	}
}

// remapSlicers keeps the selections of slicers on their items when the items
// of the cache have moved.
func (w *Workbook) remapSlicers(j *pvJob) {
	var id string
	for ext := range j.def.root().Child(nsMain, "extLst").Elements() {
		if v := attr(ext.Child(nsX14, "pivotCacheDefinition"), "pivotCacheId"); v != "" {
			id = v
		}
	}
	if id == "" {
		return
	}
	for _, x := range w.partsOfType(ctSlicerCache) {
		tabular := x.root().Child(nsX14, "data").Child(nsX14, "tabular")
		if attr(tabular, "pivotCacheId") != id {
			continue
		}
		name := attr(x.root(), "sourceName")
		was, now := j.old.field(name), j.cache.field(name)
		if was < 0 || now < 0 {
			continue
		}
		oldItems, newItems := j.old.fields[was].layoutItems(), j.cache.fields[now].layoutItems()
		same := len(oldItems) == len(newItems)
		for i := 0; same && i < len(oldItems); i++ {
			same = oldItems[i].key() == newItems[i].key()
		}
		if same {
			continue
		}
		at := map[pvValue]int{}
		for i, v := range newItems {
			at[v.key()] = i
		}
		list := tabular.Child(nsX14, "items")
		out := el(list.QName())
		had := map[int]bool{}
		for n := range list.Elements() {
			i := attrInt(n, "x", 0)
			if i < 0 || i >= len(oldItems) {
				continue
			}
			to, ok := at[oldItems[i].key()]
			if !ok {
				continue
			}
			had[to] = true
			setAttr(n, "x", strconv.Itoa(to))
			out.raw += string(n.XML())
		}
		tag := "i"
		if p := list.Prefix(); p != "" {
			tag = p + ":i"
		}
		for i := range newItems {
			if !had[i] {
				out.raw += "<" + tag + ` x="` + strconv.Itoa(i) + `" s="1"/>`
				had[i] = true
			}
		}
		out.num("count", len(had))
		if _, err := list.ReplaceXML(out.xml("")); err == nil {
			x.touch()
		}
	}
}

// commitPivots writes what was prepared.
func (w *Workbook) commitPivots(jobs []*pvJob, cfg refreshConfig) error {
	for _, j := range jobs {
		if j.status != PivotRefreshed {
			continue
		}
		if j.reread || j.dirty {
			if err := w.writeCache(j, cfg); err != nil {
				return err
			}
			w.remapSlicers(j)
		}
		for _, p := range j.tables {
			if err := p.writeCells(); err != nil {
				return err
			}
			if err := w.writeTable(j.cache, p); err != nil {
				return err
			}
			for _, code := range p.defects {
				message := "part of the pivot table could not be applied"
				if code == "xlsx.pivot-field-removed" {
					message = "fields that are no longer in the source left the pivot table: " + strings.Join(p.gone, ", ")
				}
				w.defect(code, diag.Dropped, p.table.part.Name(), message)
			}
		}
	}
	w.stale()
	return nil
}

func (w *Workbook) runPivots(jobs []*pvJob, change pivotChange, cfg refreshConfig) ([]PivotRefresh, error) {
	for _, j := range jobs {
		if err := w.preparePivots(j, change); err != nil {
			return nil, err
		}
	}
	if err := w.checkRoom(jobs); err != nil {
		return nil, err
	}
	if err := w.commitPivots(jobs, cfg); err != nil {
		return nil, err
	}
	var out []PivotRefresh
	for _, j := range jobs {
		for _, p := range j.tables {
			out = append(out, PivotRefresh{p.table, j.status})
		}
	}
	return out, nil
}

// RefreshPivotTables reads the sources of the pivot tables anew, rebuilds
// their caches and writes the cells of every table, and says what became of
// each. A table whose source cannot be read is left as it was; that is an
// outcome, not an error.
//
// Nothing else refreshes: opening and saving a workbook keep the cells the
// file holds. Refreshing recalculates no formula; [Workbook.Recalculate]
// afterwards brings those that read the tables up to date.
//
// A table that would grow over filled cells makes the whole call fail with a
// [*PivotOverlapError], and nothing is changed.
func (w *Workbook) RefreshPivotTables(opts ...RefreshOption) ([]PivotRefresh, error) {
	return w.refreshPivots(nil, opts)
}

// Refresh is [Workbook.RefreshPivotTables] for this table and those that share
// its cache, whose items move with it.
func (p *PivotTable) Refresh(opts ...RefreshOption) ([]PivotRefresh, error) {
	return p.s.wb.refreshPivots(p, opts)
}

func (w *Workbook) refreshPivots(only *PivotTable, opts []RefreshOption) ([]PivotRefresh, error) {
	var cfg refreshConfig
	for _, o := range opts {
		o.applyRefresh(&cfg)
	}
	jobs, err := w.pivotJobs()
	if err != nil {
		return nil, err
	}
	if only != nil {
		jobs = slices.DeleteFunc(jobs, func(j *pvJob) bool { return !j.has(only) })
		if len(jobs) == 0 {
			return nil, pivotInvalid("the pivot table has been removed")
		}
	}
	for _, j := range jobs {
		j.reread = true
	}
	return w.runPivots(jobs, pivotChange{}, cfg)
}

func (j *pvJob) has(t *PivotTable) bool {
	return slices.ContainsFunc(j.tables, func(p *pvPlan) bool { return p.table.part == t.part })
}
