package spreadsheet

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Creating, changing and removing pivot tables.

// load reads the table with its cache and stored records.
func (p *PivotTable) load() (*pvTable, *pvCache, error) {
	w := p.s.wb
	part := p.cachePart()
	if part == nil {
		return nil, nil, pivotInvalid("the pivot table has no cache")
	}
	def, err := w.xml(part)
	if err != nil {
		return nil, nil, err
	}
	j, err := w.newPivotJob(def)
	if err != nil {
		return nil, nil, err
	}
	c, err := w.loadCache(def.root(), j.recordsRoot())
	if err != nil {
		return nil, nil, err
	}
	x, err := w.xml(p.part)
	if err != nil {
		return nil, nil, err
	}
	t, err := loadPivotTable(x, c)
	return t, c, err
}

// Layout returns what the table shows and how. It is the zero PivotLayout for
// a table that cannot be read, which [Workbook.Defects] then tells of.
func (p *PivotTable) Layout() PivotLayout {
	t, c, err := p.load()
	if err != nil {
		p.s.defect("xlsx.pivot-table-unreadable", diag.Dropped, err.Error(), Ref{})
		return PivotLayout{}
	}
	m := &pvModel{c: c, t: t}
	l := PivotLayout{NoGrandTotalRow: !t.grandRow, NoGrandTotalColumn: !t.grandCol,
		DataOnRows: slices.Contains(t.rows, pivotDataPseudo)}
	compact, outline := t.compact, t.outline
	for _, i := range append(slices.Clone(t.rows), t.cols...) {
		if i >= 0 {
			compact, outline = t.fields[i].compact, t.fields[i].outline
			break
		}
	}
	switch {
	case compact:
	case outline:
		l.Form = PivotOutline
	default:
		l.Form = PivotTabular
	}
	field := func(i int) PivotField {
		f := t.fields[i]
		out := PivotField{Name: c.fields[i].name, Sort: f.sort, NoSubtotal: !f.defaultSubtotal && len(f.funcs) == 0,
			Subtotals: slices.Clone(f.funcs), SubtotalsBelow: !f.top}
		if f.sortData >= 0 && f.sortData < len(t.data) {
			out.SortByData = t.data[f.sortData].caption(c)
		}
		for pos, it := range f.items {
			if it.hidden {
				out.Hidden = append(out.Hidden, m.itemLabel(i, pos))
			}
		}
		for _, filter := range t.filters {
			if filter.field == i {
				o := filter.options
				if filter.data > 0 && filter.data < len(t.data) {
					o.Data = t.data[filter.data].caption(c)
				}
				out.Filter = &o
			}
		}
		return out
	}
	for _, i := range t.rows {
		if i >= 0 {
			l.Rows = append(l.Rows, field(i))
		}
	}
	for _, i := range t.cols {
		if i >= 0 {
			l.Columns = append(l.Columns, field(i))
		}
	}
	for _, page := range t.pages {
		f := field(page.field)
		if page.item != nil {
			if pos := slices.IndexFunc(t.fields[page.field].items, func(it pvItem) bool { return it.key == *page.item }); pos >= 0 {
				f.Item = m.itemLabel(page.field, pos)
			}
		}
		l.Pages = append(l.Pages, f)
	}
	for _, d := range t.data {
		out := PivotData{Field: c.fields[d.field].name, Function: d.function, Name: d.caption(c), ShowAs: d.show}
		if d.numFmt != 0 {
			out.NumberFormat = p.s.wb.Styles().code(d.numFmt)
		}
		if usesBaseField(d.show) && d.baseField >= 0 && d.baseField < len(c.fields) {
			out.BaseField = c.fields[d.baseField].name
			switch {
			case !usesBaseItem(d.show):
			case d.baseItem == pivotPrevious:
				out.BaseItem = PivotPreviousItem
			case d.baseItem == pivotNext:
				out.BaseItem = PivotNextItem
			case d.baseKey != nil:
				if pos := slices.IndexFunc(t.fields[d.baseField].items, func(it pvItem) bool { return it.key == *d.baseKey }); pos >= 0 {
					out.BaseItem = m.itemLabel(d.baseField, pos)
				}
			}
		}
		l.Data = append(l.Data, out)
	}
	return l
}

func usesBaseField(s PivotShowAs) bool {
	switch s {
	case ShowDifference, ShowPercent, ShowPercentDifference, ShowRunningTotal, ShowPercentRunningTotal, ShowRankAscending,
		ShowRankDescending, ShowPercentOfParent:
		return true
	}
	return false
}

func usesBaseItem(s PivotShowAs) bool {
	return s == ShowDifference || s == ShowPercent || s == ShowPercentDifference
}

// applyLayout makes the table model what l describes.
func (w *Workbook) applyLayout(t *pvTable, c *pvCache, l PivotLayout) error {
	m := &pvModel{c: c, t: t}
	used := map[int]bool{}
	find := func(name string) (int, error) {
		i := c.field(name)
		if i < 0 {
			return 0, pivotInvalid("there is no field " + strconv.Quote(name))
		}
		return i, nil
	}
	axis := func(list []PivotField, was []int) ([]int, error) {
		var out []int
		for _, f := range list {
			i, err := find(f.Name)
			if err != nil {
				return nil, err
			}
			if used[i] || c.fields[i].formula != "" {
				return nil, pivotInvalid("field " + strconv.Quote(f.Name) + " cannot be put on an axis twice, or be calculated")
			}
			used[i] = true
			out = append(out, i)
		}
		// The place of the data fields among the others is kept.
		if at := slices.Index(was, pivotDataPseudo); at >= 0 && at < len(out) {
			out = slices.Insert(out, at, pivotDataPseudo)
		}
		return out, nil
	}
	oldRows, oldCols := t.rows, t.cols
	if l.DataOnRows != slices.Contains(oldRows, pivotDataPseudo) {
		oldRows, oldCols = nil, nil
	}
	rows, err := axis(l.Rows, oldRows)
	if err != nil {
		return err
	}
	cols, err := axis(l.Columns, oldCols)
	if err != nil {
		return err
	}
	var pages []pvPage
	pageFields, err := axis(l.Pages, nil)
	if err != nil {
		return err
	}
	for _, i := range pageFields {
		page := pvPage{field: i}
		if at := slices.IndexFunc(t.pages, func(p pvPage) bool { return p.field == i }); at >= 0 {
			page.node = t.pages[at].node
		}
		pages = append(pages, page)
	}

	var data []pvData
	taken := map[int]bool{}
	for _, d := range l.Data {
		i, err := find(d.Field)
		if err != nil {
			return err
		}
		out := pvData{field: i, name: d.Name, function: d.Function, show: d.ShowAs, baseField: -1, baseItem: pivotNoBaseItem}
		if out.function == "" || c.fields[i].formula != "" {
			out.function = PivotSum
		}
		if _, known := pivotFunctionWords[out.function]; !known {
			return pivotInvalid("there is no summary function " + strconv.Quote(string(out.function)))
		}
		if out.show == "" {
			out.show = ShowNormal
		}
		if d.Name != "" && c.field(d.Name) >= 0 {
			return pivotInvalid("a data field cannot be named as a field is: " + strconv.Quote(d.Name))
		}
		if out.name == "" {
			out.name = out.caption(c)
		}
		// A name is given once.
		for name, n := out.name, 2; slices.ContainsFunc(data, func(o pvData) bool { return strings.EqualFold(o.name, out.name) }); n++ {
			out.name = name + strconv.Itoa(n)
		}
		for k, old := range t.data {
			if !taken[k] && old.field == i && strings.EqualFold(old.caption(c), out.name) {
				out.node, taken[k] = old.node, true
				break
			}
		}
		if usesBaseField(out.show) {
			base := d.BaseField
			if base == "" && len(l.Rows) > 0 {
				base = l.Rows[0].Name
			}
			if out.baseField, err = find(base); err != nil {
				return err
			}
		}
		if d.NumberFormat != "" {
			if out.numFmt, err = w.Styles().numberFormatID(d.NumberFormat); err != nil {
				return err
			}
		} else if out.node.IsZero() {
			out.numFmt = 0
		}
		data = append(data, out)
	}
	filtered := t.filters
	t.rows, t.cols, t.pages, t.data, t.filters = rows, cols, pages, data, nil
	t.grandRow, t.grandCol = !l.NoGrandTotalRow, !l.NoGrandTotalColumn
	t.dataOnRows = l.DataOnRows
	t.compact, t.outline = l.Form == PivotCompact, l.Form != PivotTabular
	for _, f := range t.fields {
		f.compact, f.outline = t.compact, t.outline
	}
	t.placeData()
	if len(t.rows) > maxPivotAxis || len(t.cols) > maxPivotAxis {
		return &diag.LimitError{Limit: "PivotFields", Max: maxPivotAxis}
	}

	listed := append(append(slices.Clone(l.Rows), l.Columns...), l.Pages...)
	for _, spec := range listed {
		i := c.field(spec.Name)
		f := t.fields[i]
		f.sort, f.top = spec.Sort, !spec.SubtotalsBelow
		f.funcs = slices.Clone(spec.Subtotals)
		f.defaultSubtotal = !spec.NoSubtotal && len(spec.Subtotals) == 0
		sortData := -1
		if spec.SortByData != "" {
			if sortData = t.dataIndex(c, spec.SortByData); sortData < 0 {
				return pivotInvalid("there is no data field " + strconv.Quote(spec.SortByData))
			}
		}
		f.changed = f.changed || sortData != f.sortData
		f.sortData = sortData
		if o := spec.Filter; o != nil {
			filter := pvFilter{field: i, options: *o}
			if o.Data != "" {
				if filter.data = t.dataIndex(c, o.Data); filter.data < 0 {
					return pivotInvalid("there is no data field " + strconv.Quote(o.Data))
				}
				filter.options.Data = ""
			}
			for _, old := range filtered {
				was := old.options
				if old.field == i && old.data == filter.data && was == filter.options {
					filter.node = old.node
				}
			}
			t.filters = append(t.filters, filter)
		}
	}
	t.arrange(c)

	position := func(field int, label string) (int, error) {
		for pos := range t.fields[field].items {
			if strings.EqualFold(m.itemLabel(field, pos), label) {
				return pos, nil
			}
		}
		return 0, pivotInvalid("field " + strconv.Quote(c.fields[field].name) + " has no item " + strconv.Quote(label))
	}
	for i, f := range t.fields {
		if !used[i] {
			for k := range f.items {
				f.items[k].hidden = false
			}
		}
	}
	for _, spec := range listed {
		i := c.field(spec.Name)
		f := t.fields[i]
		for k := range f.items {
			f.items[k].hidden = false
		}
		for _, label := range spec.Hidden {
			pos, err := position(i, label)
			if err != nil {
				return err
			}
			f.items[pos].hidden = true
		}
	}
	for k, spec := range l.Pages {
		i := t.pages[k].field
		t.fields[i].multiple = spec.Item == "" && len(spec.Hidden) > 0
		if spec.Item != "" {
			pos, err := position(i, spec.Item)
			if err != nil {
				return err
			}
			key := t.fields[i].items[pos].key
			t.pages[k].item = &key
		}
	}
	for k, d := range l.Data {
		out := &t.data[k]
		if !usesBaseItem(out.show) {
			continue
		}
		switch d.BaseItem {
		case "", PivotPreviousItem:
			out.baseItem = pivotPrevious
		case PivotNextItem:
			out.baseItem = pivotNext
		default:
			// The base field lists its items even when it is on no axis.
			t.fields[out.baseField].listed = true
			t.arrange(c)
			pos, err := position(out.baseField, d.BaseItem)
			if err != nil {
				return err
			}
			key := t.fields[out.baseField].items[pos].key
			out.baseKey, out.baseItem = &key, pos
		}
	}
	return nil
}

// change rebuilds the cache of the table from its stored records after a
// change, reading the source only when no records are stored.
func (p *PivotTable) change(change pivotChange) error {
	w := p.s.wb
	jobs, err := w.pivotJobs()
	if err != nil {
		return err
	}
	jobs = slices.DeleteFunc(jobs, func(j *pvJob) bool { return !j.has(p) })
	if len(jobs) == 0 {
		return pivotInvalid("the pivot table has been removed")
	}
	// A change of fields or records is written to the cache.
	jobs[0].reread = change.cache != nil
	change.only = p.part
	out, err := w.runPivots(jobs, change, refreshConfig{})
	if err != nil {
		return err
	}
	if len(out) > 0 && out[0].Status != PivotRefreshed {
		return diag.NewError(diag.ErrUnsupported, "xlsx.pivot-source", diag.Location{Part: p.part.Name()},
			"the records of the pivot table cannot be read")
	}
	return nil
}

// SetLayout changes what the table shows and lays it out again from the
// records of its cache; it does not read the source (see [PivotTable.Refresh]).
// Fields that the layout does not name leave the table. A table that would
// grow over filled cells is a [*PivotOverlapError] and nothing changes.
func (p *PivotTable) SetLayout(l PivotLayout) error {
	return p.change(pivotChange{table: func(t *pvTable, c *pvCache) error { return p.s.wb.applyLayout(t, c, l) }})
}

// Group groups the values of a field by date part or number range, for every
// table of the cache. It reads the source.
func (p *PivotTable) Group(g PivotGroup) error {
	return p.change(pivotChange{cache: func(c *pvCache) error { return c.addGroup(g) }})
}

// Ungroup removes the grouping of a field; a field that grouping added leaves
// the cache and its tables.
func (p *PivotTable) Ungroup(field string) error {
	return p.change(pivotChange{cache: func(c *pvCache) error {
		i := c.field(field)
		if i < 0 || c.fields[i].group == nil {
			return pivotInvalid("field " + strconv.Quote(field) + " is not grouped")
		}
		if c.fields[i].database {
			c.fields[i].group = nil
			return nil
		}
		c.removeField(i)
		return nil
	}})
}

// AddCalculatedField adds a field whose value is a formula over the sums of
// other fields, to be used as a data field. It reads the source.
func (p *PivotTable) AddCalculatedField(f CalculatedField) error {
	return p.change(pivotChange{cache: func(c *pvCache) error { return c.addCalculated(f) }})
}

// RemoveCalculatedField removes a calculated field from the cache and from the
// tables that show it.
func (p *PivotTable) RemoveCalculatedField(name string) error {
	return p.change(pivotChange{cache: func(c *pvCache) error {
		i := c.field(name)
		if i < 0 || c.fields[i].formula == "" {
			return pivotInvalid("there is no calculated field " + strconv.Quote(name))
		}
		c.removeField(i)
		return nil
	}})
}

// AddCalculatedItem adds an item to a field, computed from its other items:
// "East+West". It reads the source.
func (p *PivotTable) AddCalculatedItem(field string, item CalculatedField) error {
	return p.change(pivotChange{cache: func(c *pvCache) error {
		i := c.field(field)
		if i < 0 || !c.fields[i].database || c.fields[i].group != nil {
			return pivotInvalid("field " + strconv.Quote(field) + " cannot have calculated items")
		}
		f := c.fields[i]
		formula := compilePivotFormula(item.Formula, func(name string) (int, bool) {
			at := slices.IndexFunc(f.items, func(v pvValue) bool { return strings.EqualFold(v.label(c.ctx), name) })
			return at, at >= 0
		})
		if _, exists := f.index[textValue(item.Name).key()]; exists || item.Name == "" || formula == nil {
			return pivotInvalid("the calculated item " + strconv.Quote(item.Name) + " is taken or cannot be read")
		}
		f.made++
		f.shared = true
		at := f.add(textValue(item.Name))
		c.calcItems = append(c.calcItems, pvCalcItem{field: i, item: int(at), formula: strings.TrimPrefix(item.Formula, "=")})
		return nil
	}})
}

// RemoveCalculatedItem removes a calculated item from a field. It reads the
// source.
func (p *PivotTable) RemoveCalculatedItem(field, name string) error {
	return p.change(pivotChange{cache: func(c *pvCache) error {
		i := c.field(field)
		for k, item := range c.calcItems {
			if item.field != i || !strings.EqualFold(c.fields[i].items[item.item].label(c.ctx), name) {
				continue
			}
			// No record names a calculated item, so those after it just move up.
			f := c.fields[i]
			delete(f.index, f.items[item.item].key())
			f.items = slices.Delete(f.items, item.item, item.item+1)
			for j := item.item; j < len(f.items); j++ {
				f.index[f.items[j].key()] = int32(j)
			}
			f.made--
			c.calcItems = slices.Delete(c.calcItems, k, k+1)
			for j := range c.calcItems {
				if c.calcItems[j].field == i && c.calcItems[j].item > item.item {
					c.calcItems[j].item--
				}
			}
			return nil
		}
		return pivotInvalid("there is no calculated item " + strconv.Quote(name))
	}})
}

func (c *pvCache) addCalculated(f CalculatedField) error {
	if f.Name == "" || c.field(f.Name) >= 0 {
		return pivotInvalid("the field name " + strconv.Quote(f.Name) + " is empty or taken")
	}
	formula := compilePivotFormula(f.Formula, func(name string) (int, bool) {
		i := c.field(name)
		return i, i >= 0
	})
	if formula == nil {
		return pivotInvalid("not a formula: " + strconv.Quote(f.Formula))
	}
	c.fields = append(c.fields, &pvField{name: f.Name, formula: strings.TrimPrefix(f.Formula, "=")})
	return nil
}

func (c *pvCache) addGroup(g PivotGroup) error {
	source := c.field(g.Field)
	if source < 0 || !c.fields[source].database {
		return pivotInvalid("there is no source field " + strconv.Quote(g.Field))
	}
	by := g.By
	if by == "" {
		by = "range"
	}
	group := &pvGroup{base: source, by: by, start: g.Start, end: g.End, interval: g.Interval,
		autoStart: g.Start == 0 && g.End == 0, autoEnd: g.Start == 0 && g.End == 0}
	if group.interval == 0 {
		group.interval = 1
	}
	i := source
	if g.Name != "" && !strings.EqualFold(g.Name, g.Field) {
		if i = c.field(g.Name); i < 0 {
			i = len(c.fields)
			c.fields = append(c.fields, &pvField{name: g.Name})
		} else if c.fields[i].database || c.fields[i].group == nil {
			return pivotInvalid("the field name " + strconv.Quote(g.Name) + " is taken")
		}
	}
	c.fields[i].group = group
	return nil
}

// removeField takes a field that is not a source column out of the cache.
func (c *pvCache) removeField(i int) {
	c.fields = slices.Delete(c.fields, i, i+1)
	for _, f := range c.fields {
		if g := f.group; g != nil {
			switch {
			case g.base == i:
				f.group = nil
			case g.base > i:
				g.base--
			}
		}
	}
	for k := range c.calcItems {
		if c.calcItems[k].field > i {
			c.calcItems[k].field--
		}
	}
}

// AddPivotTable makes a pivot table whose body has its top left cell at at,
// reads its source and writes its cells. Page fields go in the rows above at,
// one each, followed by an empty row; a table without the room is moved down.
// A table that would cover filled cells is a [*PivotOverlapError] and nothing
// changes.
func (s *Sheet) AddPivotTable(at Ref, o PivotOptions) (*PivotTable, error) {
	if err := s.Load(); err != nil {
		return nil, err
	}
	w := s.wb
	if s.kind != Worksheet || !at.Valid() {
		return nil, pivotInvalid("a pivot table needs a cell of a worksheet")
	}
	taken := map[string]bool{}
	for _, t := range w.PivotTables() {
		taken[strings.ToLower(t.Name())] = true
	}
	name := o.Name
	for n := 1; name == "" || o.Name == "" && taken[strings.ToLower(name)]; n++ {
		name = "PivotTable" + strconv.Itoa(n)
	}
	if taken[strings.ToLower(name)] {
		return nil, pivotInvalid("the name " + strconv.Quote(name) + " is taken")
	}
	src := o.Source
	if src.Name == "" && src.Sheet == "" {
		src.Sheet = s.name
	}
	if src.Name == "" {
		g, err := ParseRange(src.Range)
		if err != nil {
			return nil, err
		}
		src.Range = g.stored()
		if from := w.Sheet(src.Sheet); from != nil {
			src.Sheet = from.name
		}
	}
	id := 1
	for n := range w.book.root().Child(nsMain, "pivotCaches").Elements() {
		id = max(id, attrInt(n, "cacheId", 0)+1)
	}
	source := el("worksheetSource")
	if src.Name != "" {
		source.set("name", src.Name)
	} else {
		source.set("ref", src.Range).set("sheet", src.Sheet)
	}
	cache := el("pivotCacheDefinition", "createdVersion", "6", "refreshedVersion", "6", "minRefreshableVersion", "3").add(
		el("cacheSource", "type", "worksheet").add(source), el("cacheFields", "count", "0"))
	style := o.Style
	if style == "" {
		style = "PivotStyleLight16"
	}
	table := el("pivotTableDefinition", "name", name, "cacheId", strconv.Itoa(id), "dataCaption", "Values",
		"updatedVersion", "6", "minRefreshableVersion", "3", "useAutoFormatting", "1", "itemPrintTitles", "1",
		"createdVersion", "6", "outline", "1", "outlineData", "1", "multipleFieldFilters", "0").add(
		el("location", "ref", at.String(), "firstHeaderRow", "1", "firstDataRow", "1", "firstDataCol", "1"),
		el("pivotTableStyleInfo", "name", style, "showRowHeaders", "1", "showColHeaders", "1", "showRowStripes", "0",
			"showColStripes", "0", "showLastColumn", "1"))
	if o.Form != PivotCompact {
		table.set("compact", "0").set("compactData", "0")
	}
	parse := func(data []byte) (*xpart, error) {
		doc, err := markup.Parse(data, markup.WithLimits(w.lim))
		if err != nil {
			return nil, err
		}
		return &xpart{nil, doc}, nil
	}
	cacheData, tableData := cache.document("", nsMain, "r", nsRel), table.document("", nsMain)
	def, err := parse(cacheData)
	if err != nil {
		return nil, err
	}
	body, err := parse(tableData)
	if err != nil {
		return nil, err
	}
	t := &PivotTable{s: s}
	job := &pvJob{def: def, reread: true, tables: []*pvPlan{{table: t, def: body}}}
	err = w.preparePivots(job, pivotChange{
		cache: func(c *pvCache) error {
			for _, g := range o.Groups {
				if err := c.addGroup(g); err != nil {
					return err
				}
			}
			for _, f := range o.CalculatedFields {
				if err := c.addCalculated(f); err != nil {
					return err
				}
			}
			return nil
		},
		table: func(m *pvTable, c *pvCache) error { return w.applyLayout(m, c, o.PivotLayout) },
	})
	if err != nil {
		return nil, err
	}
	if job.status != PivotRefreshed {
		return nil, pivotInvalid("the source cannot be read: it is missing, or a column has no header")
	}
	// A new table has no cells of its own yet: every filled one is in the way.
	job.tables[0].old = nil
	if err := w.checkRoom([]*pvJob{job}); err != nil {
		return nil, err
	}

	// Everything is in order: add the parts.
	cachePart, err := w.newPart("pivotCache/pivotCacheDefinition#", ".xml", ctPivotCache, cacheData)
	if err != nil {
		return nil, err
	}
	tablePart, err := w.newPart("pivotTables/pivotTable#", ".xml", ctPivotTable, tableData)
	if err != nil {
		return nil, err
	}
	def.part, body.part, t.part = cachePart, tablePart, tablePart
	sheetRels, err := s.part.Relationships()
	if err != nil {
		return nil, err
	}
	tableRels, err := tablePart.Relationships()
	if err != nil {
		return nil, err
	}
	sheetRels.Add(relType(w.pkg, relPivotTable), tablePart)
	tableRels.Add(relType(w.pkg, relPivotCache), cachePart)
	rel := w.main().Add(relType(w.pkg, relPivotCache), cachePart)
	root := w.book.root()
	list, err := ensure(root, workbookOrder, "pivotCaches")
	if err != nil {
		return nil, err
	}
	if _, err := appendElem(list, el("pivotCache").num("cacheId", id).set(relPrefix(root, w.pkg.Strict())+":id", rel.ID)); err != nil {
		return nil, err
	}
	w.book.touch()
	if err := w.commitPivots([]*pvJob{job}, refreshConfig{}); err != nil {
		return nil, err
	}
	return t, nil
}

// Remove takes the table off its sheet, with its cells, and its cache too when
// no other table uses it.
func (p *PivotTable) Remove() error {
	s, w := p.s, p.s.wb
	rels, err := s.part.Relationships()
	if err != nil {
		return err
	}
	var id string
	for rel := range rels.ByType(relType(w.pkg, relPivotTable)) {
		if rels.Part(rel) == p.part {
			id = rel.ID
		}
	}
	if id == "" {
		return pivotInvalid("the pivot table has been removed")
	}
	cache := p.cachePart()
	// The cells the table shows go with it, whether or not its cache can be read.
	x, err := w.xml(p.part)
	if err != nil {
		return err
	}
	plan := &pvPlan{table: p, view: &pvView{}}
	body := p.Location()
	count := 0
	for range x.root().Child(nsMain, "pageFields").Elements() {
		count++
	}
	plan.old = oldAreas(&pvTable{body: body, pageCount: count, wrap: attrInt(x.root(), "pageWrap", 0),
		overThenDown: attrBool(x.root(), "pageOverThenDown", false)})
	if err := plan.writeCells(); err != nil {
		return err
	}
	rels.Remove(id)
	w.removeTree(p.part)
	if cache != nil && !slices.ContainsFunc(w.PivotTables(), func(o *PivotTable) bool { return o.cachePart() == cache }) {
		w.dropPivotCache(cache)
	}
	w.stale()
	return nil
}

func (w *Workbook) dropPivotCache(cache *opc.Part) {
	root := w.book.root()
	list := root.Child(nsMain, "pivotCaches")
	rels := w.main()
	left := 0
	for n := range list.Elements() {
		id, _ := n.Attr(nsRel, "id")
		if rel, ok := rels.ByID(id); ok && rels.Part(rel) == cache {
			rels.Remove(id)
			n.Remove()
			continue
		}
		left++
	}
	if left == 0 && !list.IsZero() {
		list.Remove()
	}
	w.book.touch()
	w.removeTree(cache)
}
