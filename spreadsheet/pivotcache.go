package spreadsheet

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// The pivot cache (ECMA-376 Part 1, 18.10.1): the fields of the source, their
// distinct values and the records.

type pvKind uint8

// In sort order.
const (
	pvNumber pvKind = iota
	pvDate
	pvText
	pvBool
	pvError
	pvBlank
)

// pvValue is one value of a cache: a number or serial date in num, a bool as 0
// or 1, or text.
type pvValue struct {
	kind pvKind
	num  float64
	text string
}

// key is what makes two values one item: text is compared without regard to
// case, and a date is its serial number.
func (v pvValue) key() pvValue {
	switch v.kind {
	case pvText, pvError:
		v.text = strings.ToLower(v.text)
	case pvDate:
		v.kind = pvNumber
	case pvNumber:
		if v.num == 0 {
			v.num = 0 // -0
		}
	}
	return v
}

func pvCompare(a, b pvValue) int {
	ka, kb := a.key(), b.key()
	return cmp.Or(cmp.Compare(ka.kind, kb.kind), cmp.Compare(ka.num, kb.num), cmp.Compare(ka.text, kb.text))
}

// label is the text of an item.
func (v pvValue) label(system calc.NumberContext) string {
	switch v.kind {
	case pvNumber:
		return strconv.FormatFloat(v.num, 'g', 15, 64)
	case pvDate:
		t := pivotTime(v.num, system.Date1904)
		return strconv.Itoa(int(t.Month())) + "/" + strconv.Itoa(t.Day()) + "/" + strconv.Itoa(t.Year())
	case pvBool:
		if v.num != 0 {
			return "TRUE"
		}
		return "FALSE"
	case pvBlank:
		return "(blank)"
	}
	return v.text
}

// pivotTime converts a serial date of either date system.
func pivotTime(serial float64, date1904 bool) time.Time {
	base := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	if date1904 {
		base = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	days := math.Floor(serial)
	seconds := math.Round(float64((serial - days) * 86400))
	return base.AddDate(0, 0, int(days)).Add(time.Duration(seconds) * time.Second)
}

func pivotSerial(t time.Time, date1904 bool) float64 {
	base := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	if date1904 {
		base = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	return float64(t.Unix()-base.Unix()) / 86400
}

type pvField struct {
	name    string
	node    markup.Node // the stored cacheField, or zero
	formula string      // of a calculated field
	// database marks a column of the source; only those have records.
	database bool
	items    []pvValue // the distinct values
	index    map[pvValue]int32
	data     []int32 // per record, into items
	shared   bool    // the values are listed and records refer to them
	made     int     // the trailing items that are calculated items
	group    *pvGroup
}

func (f *pvField) add(v pvValue) int32 {
	k := v.key()
	if i, ok := f.index[k]; ok {
		return i
	}
	if f.index == nil {
		f.index = map[pvValue]int32{}
	}
	i := int32(len(f.items))
	f.items = append(f.items, v)
	f.index[k] = i
	return i
}

// layoutItems are the items an axis shows: those of the grouping if the field
// is grouped.
func (f *pvField) layoutItems() []pvValue {
	if f.group != nil {
		return f.group.items
	}
	return f.items
}

// pvCalcItem is a calculated item: an item of a field computed from others.
type pvCalcItem struct {
	field, item int
	formula     string
	node        markup.Node // the stored calculatedItem, or zero
}

type pvCache struct {
	ctx       calc.NumberContext
	fields    []*pvField
	records   int
	stored    bool // the records are known
	calcItems []pvCalcItem
}

func (c *pvCache) field(name string) int {
	return slices.IndexFunc(c.fields, func(f *pvField) bool { return strings.EqualFold(f.name, name) })
}

// layoutIndex is the item of field i that record r falls under, or -1 for a
// record a grouping leaves out.
func (c *pvCache) layoutIndex(i, r, depth int) int32 {
	f := c.fields[i]
	if g := f.group; g != nil {
		if g.base == i || g.base < 0 || depth > 8 {
			if r < len(f.data) && int(f.data[r]) < len(g.mapping) {
				return g.mapping[f.data[r]]
			}
			return -1
		}
		base := c.fields[g.base]
		var at int32 = -1
		if base.database {
			if r < len(base.data) {
				at = base.data[r]
			}
		} else {
			at = c.layoutIndex(g.base, r, depth+1)
		}
		if at < 0 || int(at) >= len(g.mapping) {
			return -1
		}
		return g.mapping[at]
	}
	if r < len(f.data) {
		return f.data[r]
	}
	return -1
}

func (w *Workbook) pivotContext() calc.NumberContext {
	return calc.NumberContext{Date1904: w.DateSystem() != 0}
}

// readItem reads one s, n, b, e, d or m element.
func (c *pvCache) readItem(n markup.Node) (pvValue, bool) {
	v := attr(n, "v")
	switch n.LocalName() {
	case "s":
		return pvValue{kind: pvText, text: decodeText(v)}, true
	case "n":
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return pvValue{kind: pvNumber, num: f}, err == nil
	case "b":
		out := pvValue{kind: pvBool}
		if isTrue(v) {
			out.num = 1
		}
		return out, true
	case "e":
		return pvValue{kind: pvError, text: v}, true
	case "d":
		for _, layout := range isoLayouts[:3] {
			if t, err := time.Parse(layout, v); err == nil {
				return pvValue{kind: pvDate, num: pivotSerial(t, c.ctx.Date1904)}, true
			}
		}
		return pvValue{}, false
	case "m":
		return pvValue{kind: pvBlank}, true
	}
	return pvValue{}, false
}

// loadCache reads the stored definition and records of a cache.
func (w *Workbook) loadCache(definition markup.Node, records markup.Node) (*pvCache, error) {
	c := &pvCache{ctx: w.pivotContext()}
	var columns []*pvField
	// refs maps the position of a shared item to the value's index, which
	// differ only when a file lists one value twice.
	refs := map[*pvField][]int32{}
	for n := range definition.Child(nsMain, "cacheFields").Elements() {
		if !n.Is(nsMain, "cacheField") {
			continue
		}
		if len(c.fields) >= MaxColumns*2 {
			return nil, pivotInvalid("the cache has too many fields")
		}
		f := &pvField{name: attr(n, "name"), node: n, formula: attr(n, "formula"), database: attrBool(n, "databaseField", true)}
		if shared := n.Child(nsMain, "sharedItems"); !shared.IsZero() {
			for item := range shared.Elements() {
				v, ok := c.readItem(item)
				if !ok {
					v = pvValue{kind: pvBlank}
				}
				refs[f] = append(refs[f], f.add(v))
				f.shared = true
				if attrBool(item, "f", false) {
					f.made++
				}
			}
		}
		if g := n.Child(nsMain, "fieldGroup"); !g.IsZero() {
			f.group = c.readGroup(g, len(c.fields))
		}
		c.fields = append(c.fields, f)
		if f.database {
			columns = append(columns, f)
		}
	}
	for _, f := range c.fields {
		if g := f.group; g != nil && (g.base < 0 || g.base >= len(c.fields)) {
			g.base = -1
		}
	}
	for n := range definition.Child(nsMain, "calculatedItems").Elements() {
		ref := n.Child(nsMain, "pivotArea").Child(nsMain, "references").Child(nsMain, "reference")
		field, item := attrInt(ref, "field", -1), attrInt(ref.Child(nsMain, "x"), "v", -1)
		if field >= 0 && field < len(c.fields) && item >= 0 && item < len(refs[c.fields[field]]) {
			c.calcItems = append(c.calcItems, pvCalcItem{field, int(refs[c.fields[field]][item]), attr(n, "formula"), n})
		}
	}
	if records.IsZero() {
		return c, nil
	}
	for r := range records.Elements() {
		if !r.Is(nsMain, "r") {
			continue
		}
		if (c.records+1)*max(1, len(columns)) > maxPivotSourceCells {
			return nil, &diag.LimitError{Limit: "PivotRecords", Max: maxPivotSourceCells}
		}
		i := 0
		for e := range r.Elements() {
			if i >= len(columns) {
				break
			}
			f := columns[i]
			i++
			if e.LocalName() == "x" {
				x := attrInt(e, "v", 0)
				if x < 0 || x >= len(refs[f]) {
					return nil, pivotInvalid("a record names an item the cache does not list")
				}
				f.data = append(f.data, refs[f][x])
				continue
			}
			v, ok := c.readItem(e)
			if !ok {
				v = pvValue{kind: pvBlank}
			}
			f.data = append(f.data, f.add(v))
		}
		for ; i < len(columns); i++ {
			columns[i].data = append(columns[i].data, columns[i].add(pvValue{kind: pvBlank}))
		}
		c.records++
	}
	c.stored = true
	return c, nil
}

// pivotSourceRange finds the block of cells a source names.
func (w *Workbook) pivotSourceRange(src PivotSource) (s *Sheet, g Range, headers []string, ok bool) {
	if src.Name == "" {
		s = w.Sheet(src.Sheet)
		g, err := ParseRange(src.Range)
		if !s.ok() || err != nil {
			return nil, Range{}, nil, false
		}
		return s, g, nil, true
	}
	for _, sheet := range w.sheets {
		if sheet.kind != Worksheet {
			continue
		}
		for _, t := range sheet.Tables() {
			if !strings.EqualFold(t.Name(), src.Name) {
				continue
			}
			g := t.Range()
			g.To.Row -= t.TotalsRows()
			if t.HeaderRows() == 0 {
				headers = t.columnNames()
			}
			return sheet, g, headers, true
		}
	}
	d, found := w.LookupName(src.Name, src.Sheet)
	if !found {
		d, found = w.LookupName(src.Name, "")
	}
	if !found {
		return nil, Range{}, nil, false
	}
	// A name may compute its range, so ask the calculator where it lies.
	f, err := calc.Parse(d.Formula)
	if err != nil {
		return nil, Range{}, nil, false
	}
	sheet := d.Sheet
	calc.Walk(f.Root, func(n calc.Node) bool {
		if r, is := n.(*calc.RefNode); is && sheet == "" {
			sheet = r.Sheet.First
		}
		return true
	})
	s = w.Sheet(sheet)
	if !s.ok() {
		return nil, Range{}, nil, false
	}
	var at [4]int
	for i, function := range []string{"ROW", "COLUMN", "ROWS", "COLUMNS"} {
		v, err := s.CellAt(1, 1).Evaluate(function + "(" + d.Formula + ")")
		if err != nil {
			return nil, Range{}, nil, false
		}
		for v.Kind() == calc.KindArray {
			v = v.Array().At(0, 0)
		}
		if v.Kind() != calc.KindNumber {
			return nil, Range{}, nil, false
		}
		at[i] = int(v.Num())
	}
	g = Range{Ref{at[0], at[1]}, Ref{at[0] + at[2] - 1, at[1] + at[3] - 1}}
	return s, g, nil, g.Valid()
}

func (w *Workbook) pivotCellValue(s *Sheet, row, col int) pvValue {
	c := s.CellAt(row, col)
	v := c.Value()
	switch v.Type {
	case Number:
		if c.IsDate() {
			return pvValue{kind: pvDate, num: v.Number}
		}
		return pvValue{kind: pvNumber, num: v.Number}
	case String:
		if v.Text == "" {
			return pvValue{kind: pvBlank}
		}
		return pvValue{kind: pvText, text: v.Text}
	case Bool:
		if v.Bool {
			return pvValue{kind: pvBool, num: 1}
		}
		return pvValue{kind: pvBool}
	case Error:
		return pvValue{kind: pvError, text: v.Text}
	}
	return pvValue{kind: pvBlank}
}

// buildCache reads the source anew. The fields of old are matched by name, and
// the items they had keep their order, so that what refers to an item by
// position goes on doing so. A nil cache with a nil error means the source
// cannot be read.
func (w *Workbook) buildCache(src PivotSource, old *pvCache) (*pvCache, error) {
	s, g, headers, ok := w.pivotSourceRange(src)
	if !ok {
		return nil, nil
	}
	if used, found := s.Dimension(); g.To.Row == MaxRows && found {
		g.To.Row = max(g.From.Row, used.To.Row)
	}
	first := g.From.Row + 1
	if headers != nil {
		first = g.From.Row
	}
	cols, records := g.To.Column-g.From.Column+1, max(0, g.To.Row-first+1)
	if cols*max(1, records) > maxPivotSourceCells {
		return nil, &diag.LimitError{Limit: "PivotRecords", Max: maxPivotSourceCells}
	}
	c := &pvCache{ctx: w.pivotContext(), records: records, stored: true}
	var names []string
	for i := range cols {
		var name string
		if headers != nil {
			if i < len(headers) {
				name = headers[i]
			}
		} else if v := w.pivotCellValue(s, g.From.Row, g.From.Column+i); v.kind != pvBlank {
			name = v.label(c.ctx)
		}
		if name == "" {
			return nil, nil
		}
		// A repeated header is told apart by a number, as Name2.
		unique := name
		for n := 2; equalFold(names, unique) >= 0; n++ {
			unique = name + strconv.Itoa(n)
		}
		names = append(names, unique)
		f := &pvField{name: unique, database: true, data: make([]int32, records)}
		var values []pvValue
		seen := map[pvValue]bool{}
		raw := make([]pvValue, records)
		for r := range records {
			raw[r] = w.pivotCellValue(s, first+r, g.From.Column+i)
			if k := raw[r].key(); !seen[k] {
				seen[k] = true
				values = append(values, raw[r])
			}
		}
		if j := old.field(unique); j >= 0 && old.fields[j].database {
			of := old.fields[j]
			f.node, f.group = of.node, of.group.clone()
			f.shared = of.shared
			now := map[pvValue]pvValue{}
			for _, v := range values {
				now[v.key()] = v
			}
			for _, v := range of.items[:len(of.items)-of.made] {
				if nv, ok := now[v.key()]; ok {
					f.add(nv)
				}
			}
		}
		for _, v := range values {
			f.add(v)
		}
		for r, v := range raw {
			f.data[r] = f.index[v.key()]
		}
		c.fields = append(c.fields, f)
	}
	// Calculated and grouped fields follow the columns.
	for _, of := range old.fields {
		if !of.database && c.field(of.name) < 0 {
			f := &pvField{name: of.name, node: of.node, formula: of.formula, group: of.group.clone()}
			c.fields = append(c.fields, f)
		}
	}
	for _, f := range c.fields {
		g := f.group
		if g == nil || g.base < 0 {
			continue
		}
		was := old.fields[g.base]
		if g.base = c.field(was.name); g.base >= 0 && g.by == "discrete" {
			// Named groups keep their members by value.
			before, after := was.items, c.fields[g.base].items
			if !was.database {
				before, after = was.layoutItems(), c.fields[g.base].layoutItems()
			}
			g.remapDiscrete(before, after, c.ctx)
		}
	}
	for _, item := range old.calcItems {
		of := old.fields[item.field]
		if i := c.field(of.name); i >= 0 && item.item < len(of.items) {
			f := c.fields[i]
			v := of.items[item.item]
			if _, exists := f.index[v.key()]; !exists {
				f.made++
			}
			c.calcItems = append(c.calcItems, pvCalcItem{i, int(f.add(v)), item.formula, item.node})
		}
	}
	return c, nil
}

// group brings the group items of every grouped field up to date.
func (c *pvCache) group() error {
	// Fields that group themselves come first: others may build on them.
	for _, own := range []bool{true, false} {
		for i, f := range c.fields {
			g := f.group
			if g == nil || (g.base == i) != own || g.base < 0 {
				continue
			}
			var base []pvValue
			if b := c.fields[g.base]; b.database {
				base = b.items
			} else {
				base = b.layoutItems()
			}
			if err := g.build(base, c.ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

func pivotISO(serial float64, date1904 bool) string {
	return pivotTime(serial, date1904).Format("2006-01-02T15:04:05")
}

func formatFloat(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }

func (c *pvCache) itemElem(v pvValue) *elem {
	switch v.kind {
	case pvNumber:
		return el("n", "v", formatFloat(v.num))
	case pvDate:
		return el("d", "v", pivotISO(v.num, c.ctx.Date1904))
	case pvText:
		return el("s", "v", encodeText(v.text))
	case pvBool:
		return el("b", "v", strconv.Itoa(int(v.num)))
	case pvError:
		return el("e", "v", v.text)
	}
	return el("m")
}

// sharedItems describes the values of a field (18.10.1.90); only what differs
// from the schema's defaults is written.
func (c *pvCache) sharedItems(f *pvField) *elem {
	e := el("sharedItems")
	var text, blank, number, date, long bool
	integers := true
	lo, hi := math.Inf(1), math.Inf(-1)
	dlo, dhi := math.Inf(1), math.Inf(-1)
	for _, v := range f.items {
		switch v.kind {
		case pvNumber:
			number = true
			integers = integers && v.num == math.Trunc(v.num)
			lo, hi = min(lo, v.num), max(hi, v.num)
		case pvDate:
			date = true
			dlo, dhi = min(dlo, v.num), max(dhi, v.num)
		case pvBlank:
			blank = true
		default:
			text = true
			long = long || utf8.RuneCountInString(v.text) > 255
		}
	}
	no := func(name string, value bool) {
		if !value {
			e.set(name, "0")
		}
	}
	no("containsSemiMixedTypes", text || blank)
	no("containsNonDate", text || number || !date)
	e.flag("containsDate", date)
	no("containsString", text)
	e.flag("containsBlank", blank)
	types := 0
	for _, has := range []bool{text, number, date} {
		if has {
			types++
		}
	}
	e.flag("containsMixedTypes", types > 1)
	e.flag("containsNumber", number)
	e.flag("containsInteger", number && integers)
	if number && !date {
		e.set("minValue", formatFloat(lo))
		e.set("maxValue", formatFloat(hi))
	}
	if date {
		e.set("minDate", pivotISO(dlo, c.ctx.Date1904))
		e.set("maxDate", pivotISO(dhi, c.ctx.Date1904))
	}
	if f.shared && len(f.items) > 0 {
		e.num("count", len(f.items))
	}
	e.flag("longText", long)
	if f.shared {
		for i, v := range f.items {
			e.add(c.itemElem(v).flag("f", i >= len(f.items)-f.made))
		}
	}
	return e
}

// records renders the r elements of the records part.
func (c *pvCache) recordsXML(prefix string) string {
	tag := prefix
	if tag != "" {
		tag += ":"
	}
	var columns []*pvField
	for _, f := range c.fields {
		if f.database {
			columns = append(columns, f)
		}
	}
	var b []byte
	rendered := make([][]string, len(columns))
	for i, f := range columns {
		rendered[i] = make([]string, len(f.items))
		for j, v := range f.items {
			if f.shared {
				rendered[i][j] = el("x", "v", strconv.Itoa(j)).xml(prefix)
			} else {
				rendered[i][j] = c.itemElem(v).xml(prefix)
			}
		}
	}
	for r := range c.records {
		b = append(append(append(b, '<'), tag...), 'r', '>')
		for i, f := range columns {
			b = append(b, rendered[i][f.data[r]]...)
		}
		b = append(append(append(b, '<', '/'), tag...), 'r', '>')
	}
	return string(b)
}
