package spreadsheet

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// The pivot table definition (ECMA-376 Part 1, 18.10.1.73) as a model that
// refers to items by their values, so that it survives a new cache.

// pvItem is one item element of a pivot field.
type pvItem struct {
	key               pvValue
	hidden, collapsed bool
	attrs             []string // other attributes, name and value
}

type pvTField struct {
	node                   markup.Node
	items                  []pvItem
	listed                 bool // the field has an items element
	compact, outline, top  bool
	defaultSubtotal        bool
	funcs                  []PivotFunction // custom subtotals
	sort                   PivotSort
	sortData               int // data field sorted by, or -1
	multiple               bool
	caption, subtotalTitle string
	changed                bool // sortData was set anew
}

type pvPage struct {
	node  markup.Node
	field int
	item  *pvValue // the one shown
}

type pvData struct {
	node      markup.Node
	field     int
	name      string
	function  PivotFunction
	show      PivotShowAs
	baseField int
	baseItem  int      // previous, next or none
	baseKey   *pvValue // the named base item
	numFmt    int
}

type pvFilter struct {
	node    markup.Node // the stored filter, or zero
	field   int
	data    int
	options PivotFilter
}

type pvTable struct {
	def              *xpart
	name             string
	body             Range // as stored
	pageCount        int
	wrap             int
	overThenDown     bool
	fields           []*pvTField
	rows, cols       []int
	pages            []pvPage
	data             []pvData
	filters          []pvFilter
	dataOnRows       bool
	grandRow         bool // the Grand Total row
	grandCol         bool
	indent           int
	grandCaption     string
	rowCaption       string
	colCaption       string
	dataCaption      string
	missing          string
	showMissing      bool
	outline, compact bool // the form new fields take
}

var subtotalAttrs = []struct {
	attr, item string
	function   PivotFunction
}{
	{"sumSubtotal", "sum", PivotSum}, {"countASubtotal", "countA", PivotCount}, {"avgSubtotal", "avg", PivotAverage},
	{"maxSubtotal", "max", PivotMax}, {"minSubtotal", "min", PivotMin}, {"productSubtotal", "product", PivotProduct},
	{"countSubtotal", "count", PivotCountNums}, {"stdDevSubtotal", "stdDev", PivotStdDev},
	{"stdDevPSubtotal", "stdDevP", PivotStdDevP}, {"varSubtotal", "var", PivotVar}, {"varPSubtotal", "varP", PivotVarP},
}

func subtotalItem(f PivotFunction) string {
	for _, s := range subtotalAttrs {
		if s.function == f {
			return s.item
		}
	}
	return "default"
}

func newPivotField(t *pvTable) *pvTField {
	return &pvTField{compact: t.compact, outline: t.outline, top: true, defaultSubtotal: true, sortData: -1}
}

// loadPivotTable reads a definition whose field indexes are those of c.
func loadPivotTable(def *xpart, c *pvCache) (*pvTable, error) {
	root := def.root()
	t := &pvTable{def: def, name: attr(root, "name"), dataOnRows: attrBool(root, "dataOnRows", false),
		grandRow: attrBool(root, "colGrandTotals", true), grandCol: attrBool(root, "rowGrandTotals", true),
		indent: attrInt(root, "indent", 1), grandCaption: attr(root, "grandTotalCaption"),
		rowCaption: attr(root, "rowHeaderCaption"), colCaption: attr(root, "colHeaderCaption"),
		dataCaption: attr(root, "dataCaption"), missing: attr(root, "missingCaption"),
		showMissing: attrBool(root, "showMissing", true), compact: attrBool(root, "compact", true),
		outline: attrBool(root, "outline", false) || attrBool(root, "compact", true),
		wrap:    attrInt(root, "pageWrap", 0), overThenDown: attrBool(root, "pageOverThenDown", false)}
	location := root.Child(nsMain, "location")
	body, err := ParseRange(attr(location, "ref"))
	if err != nil {
		return nil, pivotInvalid("the pivot table has no location")
	}
	t.body = body
	for n := range root.Child(nsMain, "pivotFields").Elements() {
		if !n.Is(nsMain, "pivotField") {
			continue
		}
		i := len(t.fields)
		if i >= len(c.fields) {
			return nil, pivotInvalid("the pivot table has more fields than its cache")
		}
		f := &pvTField{node: n, compact: attrBool(n, "compact", true), outline: attrBool(n, "outline", true),
			top: attrBool(n, "subtotalTop", true), defaultSubtotal: attrBool(n, "defaultSubtotal", true),
			sortData: -1, sort: PivotManual, multiple: attrBool(n, "multipleItemSelectionAllowed", false),
			caption: attr(n, "name"), subtotalTitle: attr(n, "subtotalCaption")}
		switch attr(n, "sortType") {
		case "ascending":
			f.sort = PivotAscending
		case "descending":
			f.sort = PivotDescending
		}
		for _, s := range subtotalAttrs {
			if attrBool(n, s.attr, false) {
				f.funcs = append(f.funcs, s.function)
			}
		}
		reference := n.Child(nsMain, "autoSortScope").Child(nsMain, "references").Child(nsMain, "reference")
		if attr(reference, "field") == strconv.Itoa(pivotValuesField) {
			f.sortData = attrInt(reference.Child(nsMain, "x"), "v", 0)
		}
		items := n.Child(nsMain, "items")
		f.listed = !items.IsZero()
		values := c.fields[i].layoutItems()
		for item := range items.Elements() {
			x, ok := item.Attr("", "x")
			if !ok || attr(item, "t") != "" && attr(item, "t") != "data" {
				continue
			}
			at, err := strconv.Atoi(x)
			if err != nil || at < 0 || at >= len(values) {
				continue
			}
			it := pvItem{key: values[at].key(), hidden: attrBool(item, "h", false), collapsed: !attrBool(item, "sd", true)}
			for a := range item.Attrs() {
				if a.Name.Space == "" && a.Name.Local != "x" && a.Name.Local != "h" && a.Name.Local != "sd" {
					it.attrs = append(it.attrs, a.Name.Local, a.Value)
				}
			}
			f.items = append(f.items, it)
		}
		t.fields = append(t.fields, f)
	}
	for len(t.fields) < len(c.fields) {
		t.fields = append(t.fields, newPivotField(t))
	}
	valid := func(i int) bool { return i >= 0 && i < len(t.fields) }
	axis := func(name string) (out []int) {
		for n := range root.Child(nsMain, name).Elements() {
			if x := attrInt(n, "x", 0); (valid(x) || x == pivotDataPseudo) && !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
		return out
	}
	t.rows, t.cols = axis("rowFields"), axis("colFields")
	if len(t.rows) > maxPivotAxis || len(t.cols) > maxPivotAxis {
		return nil, &diag.LimitError{Limit: "PivotFields", Max: maxPivotAxis}
	}
	for n := range root.Child(nsMain, "pageFields").Elements() {
		p := pvPage{node: n, field: attrInt(n, "fld", -1)}
		if !valid(p.field) {
			continue
		}
		if x := attrInt(n, "item", -1); x >= 0 && x < len(t.fields[p.field].items) {
			key := t.fields[p.field].items[x].key
			p.item = &key
		}
		t.pages = append(t.pages, p)
	}
	t.pageCount = len(t.pages)
	for n := range root.Child(nsMain, "dataFields").Elements() {
		d := pvData{node: n, field: attrInt(n, "fld", -1), name: attr(n, "name"),
			function: PivotFunction(attr(n, "subtotal")), show: PivotShowAs(attr(n, "showDataAs")),
			baseField: attrInt(n, "baseField", -1), baseItem: attrInt(n, "baseItem", pivotNoBaseItem),
			numFmt: attrInt(n, "numFmtId", 0)}
		if !valid(d.field) {
			continue
		}
		if d.function == "" {
			d.function = PivotSum
		}
		if d.show == "" {
			d.show = ShowNormal
		}
		for ext := range n.Child(nsMain, "extLst").Elements() {
			if as := attr(ext.Child(nsX14, "dataField"), "pivotShowAs"); as != "" {
				d.show = PivotShowAs(as)
			}
		}
		if valid(d.baseField) && d.baseItem >= 0 && d.baseItem < len(t.fields[d.baseField].items) {
			key := t.fields[d.baseField].items[d.baseItem].key
			d.baseKey = &key
		}
		t.data = append(t.data, d)
	}
	for n := range root.Child(nsMain, "filters").Elements() {
		f := pvFilter{node: n, field: attrInt(n, "fld", -1), data: attrInt(n, "iMeasureFld", 0),
			options: PivotFilter{Type: attr(n, "type"), Value: attr(n, "stringValue1"), Value2: attr(n, "stringValue2")}}
		column := n.Child(nsMain, "autoFilter").Child(nsMain, "filterColumn")
		if top := column.Child(nsMain, "top10"); !top.IsZero() {
			f.options.Value = attr(top, "val")
			f.options.Bottom = !attrBool(top, "top", true)
		} else {
			i := 0
			for custom := range column.Child(nsMain, "customFilters").Elements() {
				if strings.HasPrefix(f.options.Type, "value") {
					if i == 0 {
						f.options.Value = attr(custom, "val")
					} else {
						f.options.Value2 = attr(custom, "val")
					}
				}
				i++
			}
		}
		if valid(f.field) {
			t.filters = append(t.filters, f)
		}
	}
	return t, nil
}

// onAxis reports where field i is: "axisRow", "axisCol", "axisPage" or "".
func (t *pvTable) onAxis(i int) string {
	switch {
	case slices.Contains(t.rows, i):
		return "axisRow"
	case slices.Contains(t.cols, i):
		return "axisCol"
	case slices.ContainsFunc(t.pages, func(p pvPage) bool { return p.field == i }):
		return "axisPage"
	}
	return ""
}

// placeData puts the field that stands for several data fields on an axis, and
// takes it off when there are not several.
func (t *pvTable) placeData() {
	many := len(t.data) > 1
	drop := func(list []int) []int {
		return slices.DeleteFunc(list, func(i int) bool { return i == pivotDataPseudo })
	}
	if !many {
		t.rows, t.cols = drop(t.rows), drop(t.cols)
		return
	}
	if !slices.Contains(t.rows, pivotDataPseudo) && !slices.Contains(t.cols, pivotDataPseudo) {
		if t.dataOnRows {
			t.rows = append(t.rows, pivotDataPseudo)
		} else {
			t.cols = append(t.cols, pivotDataPseudo)
		}
	}
}

// arrange brings the items of every field into line with the cache: items
// that are gone are dropped and new ones placed by the field's order.
func (t *pvTable) arrange(c *pvCache) {
	for i, f := range t.fields {
		if !f.listed && t.onAxis(i) == "" {
			f.items = nil
			continue
		}
		f.listed = true
		values := c.fields[i].layoutItems()
		now := map[pvValue]int{}
		for j, v := range values {
			if _, ok := now[v.key()]; !ok {
				now[v.key()] = j
			}
		}
		kept := f.items[:0:0]
		have := map[pvValue]bool{}
		for _, it := range f.items {
			if _, ok := now[it.key]; ok && !have[it.key] {
				have[it.key] = true
				kept = append(kept, it)
			}
		}
		var added []pvItem
		for _, v := range values {
			if k := v.key(); !have[k] {
				have[k] = true
				added = append(added, pvItem{key: k})
			}
		}
		if f.sort == PivotManual {
			if len(kept) > 0 && c.fields[i].group == nil {
				slices.SortStableFunc(added, func(a, b pvItem) int { return pvCompare(a.key, b.key) })
			}
			f.items = append(kept, added...)
			continue
		}
		f.items = append(kept, added...)
		grouped := c.fields[i].group != nil
		slices.SortStableFunc(f.items, func(a, b pvItem) int {
			x := 0
			if grouped {
				x = now[a.key] - now[b.key]
			} else {
				x = pvCompare(a.key, b.key)
				// Blank items stay last in either direction.
				if a.key.kind == pvBlank || b.key.kind == pvBlank {
					return x
				}
			}
			if f.sort == PivotDescending {
				return -x
			}
			return x
		})
	}
}

// positions maps the layout items of field i to their places in its item list.
func (t *pvTable) positions(c *pvCache, i int) []int {
	at := map[pvValue]int{}
	for p, it := range t.fields[i].items {
		at[it.key] = p
	}
	values := c.fields[i].layoutItems()
	out := make([]int, len(values))
	for j, v := range values {
		p, ok := at[v.key()]
		if !ok {
			p = -1
		}
		out[j] = p
	}
	return out
}

// remap renumbers the fields for a new cache, dropping what refers to a field
// that is gone, and names what was dropped.
func (t *pvTable) remap(old, c *pvCache) (gone []string) {
	to := make([]int, len(t.fields))
	fields := make([]*pvTField, len(c.fields))
	for i := range t.fields {
		to[i] = c.field(old.fields[i].name)
		if to[i] >= 0 && fields[to[i]] == nil {
			fields[to[i]] = t.fields[i]
		} else {
			to[i] = -1
		}
	}
	for i := range fields {
		if fields[i] == nil {
			fields[i] = newPivotField(t)
		}
	}
	move := func(i int) int {
		if i == pivotDataPseudo {
			return i
		}
		if i < 0 || i >= len(to) {
			return -1
		}
		if to[i] < 0 && !slices.Contains(gone, old.fields[i].name) {
			gone = append(gone, old.fields[i].name)
		}
		return to[i]
	}
	axis := func(list []int) (out []int) {
		for _, i := range list {
			if j := move(i); j != -1 {
				out = append(out, j)
			}
		}
		return out
	}
	t.rows, t.cols = axis(t.rows), axis(t.cols)
	pages := t.pages[:0]
	for _, p := range t.pages {
		if p.field = move(p.field); p.field >= 0 {
			pages = append(pages, p)
		}
	}
	t.pages = pages
	// Positions of the data fields are what sorting and filters refer to.
	dataTo := make([]int, len(t.data))
	data := t.data[:0]
	for i, d := range t.data {
		dataTo[i] = -1
		if d.field = move(d.field); d.field < 0 {
			continue
		}
		if d.baseField >= 0 && d.baseField < len(to) {
			d.baseField = to[d.baseField]
		}
		dataTo[i] = len(data)
		data = append(data, d)
	}
	t.data = data
	moveData := func(i int) int {
		if i >= 0 && i < len(dataTo) {
			return dataTo[i]
		}
		return -1
	}
	for _, f := range fields {
		if f.sortData >= 0 {
			if f.sortData = moveData(f.sortData); f.sortData < 0 {
				f.changed = true
			}
		}
	}
	filters := t.filters[:0]
	for _, f := range t.filters {
		if f.field < len(to) && to[f.field] >= 0 {
			f.field, f.data = to[f.field], max(0, moveData(f.data))
			filters = append(filters, f)
		}
	}
	t.filters = filters
	t.fields = fields
	t.placeData()
	return gone
}

func (d *pvData) caption(c *pvCache) string {
	if d.name != "" {
		return d.name
	}
	return pivotFunctionWords[d.function] + " of " + c.fields[d.field].name
}

// dataIndex finds a data field by its caption or source field, or returns -1.
func (t *pvTable) dataIndex(c *pvCache, name string) int {
	i := slices.IndexFunc(t.data, func(d pvData) bool { return strings.EqualFold(d.caption(c), name) })
	if i < 0 {
		i = slices.IndexFunc(t.data, func(d pvData) bool { return strings.EqualFold(c.fields[d.field].name, name) })
	}
	return i
}
