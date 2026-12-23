package spreadsheet

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
)

// What a pivot table summarises: the records left after its filters, gathered
// under the paths of its row and column fields.

// pvStat holds what every summary function needs of some values.
type pvStat struct {
	count, nums            int
	sum, mean, m2, product float64
	min, max               float64
	err                    string // the first error met
}

func (s *pvStat) add(v pvValue) {
	switch v.kind {
	case pvBlank:
		return
	case pvError:
		if s.err == "" {
			s.err = v.text
		}
	case pvNumber, pvDate:
		x := v.num
		if s.nums == 0 {
			s.min, s.max, s.product = x, x, 1
		}
		s.nums++
		s.sum += x
		s.product *= x
		s.min, s.max = min(s.min, x), max(s.max, x)
		d := x - s.mean
		s.mean += d / float64(s.nums)
		s.m2 += float64(d * (x - s.mean))
	}
	s.count++
}

// result is a number, or the code of an error.
type pvResult struct {
	n   float64
	err string
}

func (s *pvStat) result(f PivotFunction) pvResult {
	switch {
	case f == PivotCount:
		return pvResult{n: float64(s.count)}
	case f == PivotCountNums:
		return pvResult{n: float64(s.nums)}
	case s.err != "":
		return pvResult{err: s.err}
	}
	const div = "#DIV/0!"
	switch f {
	case PivotAverage:
		if s.nums == 0 {
			return pvResult{err: div}
		}
		return pvResult{n: s.sum / float64(s.nums)}
	case PivotMax:
		return pvResult{n: s.max}
	case PivotMin:
		return pvResult{n: s.min}
	case PivotProduct:
		return pvResult{n: s.product}
	case PivotStdDev, PivotVar, PivotStdDevP, PivotVarP:
		n := s.nums
		if f == PivotStdDev || f == PivotVar {
			n--
		}
		if n <= 0 {
			return pvResult{err: div}
		}
		v := s.m2 / float64(n)
		if f == PivotStdDev || f == PivotStdDevP {
			v = math.Sqrt(v)
		}
		return pvResult{n: v}
	}
	return pvResult{n: s.sum}
}

// pvRecord is a record as one table sees it: the place of its item in the list
// of every field on an axis, and the values that are summarised.
type pvRecord struct {
	keys   []int32 // by used field
	values []pvValue
}

// pvFormula is a calculated field or item, ready to be evaluated: its names
// are placeholders for the values of refs.
type pvFormula struct {
	formula *calc.Formula
	refs    []int
}

// compilePivotFormula replaces the names of a formula, which may be quoted,
// by placeholders. lookup gives what a name stands for.
func compilePivotFormula(text string, lookup func(name string) (int, bool)) *pvFormula {
	text = strings.TrimPrefix(text, "=")
	var out strings.Builder
	p := &pvFormula{}
	place := func(name string) bool {
		ref, ok := lookup(name)
		if !ok {
			return false
		}
		i := slices.Index(p.refs, ref)
		if i < 0 {
			i = len(p.refs)
			p.refs = append(p.refs, ref)
		}
		out.WriteString("_p" + strconv.Itoa(i) + "_")
		return true
	}
	for i := 0; i < len(text); {
		switch c := text[i]; {
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(text) {
				if text[j] == c {
					if j+1 < len(text) && text[j+1] == c {
						j += 2
						continue
					}
					break
				}
				j++
			}
			if j >= len(text) {
				return nil
			}
			if c == '\'' {
				if !place(strings.ReplaceAll(text[i+1:j], "''", "'")) {
					return nil
				}
			} else {
				out.WriteString(text[i : j+1])
			}
			i = j + 1
		default:
			r, size := utf8.DecodeRuneInString(text[i:])
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
				out.WriteString(text[i : i+size])
				i += size
				continue
			}
			j := i
			for j < len(text) {
				r, size := utf8.DecodeRuneInString(text[j:])
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '.' {
					break
				}
				j += size
			}
			word := text[i:j]
			call := j < len(text) && text[j] == '('
			if call || !place(word) {
				out.WriteString(word)
			}
			i = j
		}
	}
	f, err := calc.Parse(out.String())
	if err != nil {
		return nil
	}
	p.formula = f
	return p
}

// pvNames gives a formula the values its placeholders stand for.
type pvNames []pvResult

func (pvNames) Cell(calc.Cell) calc.Value                        { return calc.Value{} }
func (pvNames) Cells(calc.Area, func(int, int, calc.Value) bool) {}
func (n pvNames) Name(_ calc.Cell, _, name string) (calc.Definition, bool) {
	rest, ok := strings.CutPrefix(name, "_p")
	i, err := strconv.Atoi(strings.TrimSuffix(rest, "_"))
	if !ok || err != nil || i < 0 || i >= len(n) {
		return calc.Definition{}, false
	}
	if n[i].err != "" {
		return calc.Definition{Value: calcValue(Value{Type: Error, Text: n[i].err})}, true
	}
	return calc.Definition{Value: calc.NumberValue(n[i].n)}, true
}

func (p *pvFormula) eval(values pvNames) pvResult {
	v, err := calc.NewEvaluator(values, calc.WithMaxSteps(1<<16)).Eval(context.Background(), p.formula, calc.Cell{Sheet: "s", Row: 1, Column: 1})
	if err != nil {
		return pvResult{err: "#VALUE!"}
	}
	for v.Kind() == calc.KindArray {
		v = v.Array().At(0, 0)
	}
	switch v.Kind() {
	case calc.KindNumber:
		return pvResult{n: v.Num()}
	case calc.KindBool:
		if v.Bool() {
			return pvResult{n: 1}
		}
		return pvResult{}
	case calc.KindError:
		return pvResult{err: v.Err().String()}
	case calc.KindBlank:
		return pvResult{}
	}
	return pvResult{err: "#VALUE!"}
}

// pvMeasure says how a data field gets its value: from a column, or from a
// formula over the sums of others.
type pvMeasure struct {
	column  int // index into the values of a record, or -1
	formula *pvFormula
	parts   []*pvMeasure // what the formula refers to
}

type pvNode struct {
	parent, pos int
	kids        map[int]int
	order       []int
}

type pvAxis struct {
	fields []int // real fields, in order
	nodes  []pvNode
}

func (a *pvAxis) child(n, pos int) (int, bool) {
	k, ok := a.nodes[n].kids[pos]
	return k, ok
}

func (a *pvAxis) add(n, pos int) int {
	if k, ok := a.child(n, pos); ok {
		return k
	}
	k := len(a.nodes)
	a.nodes = append(a.nodes, pvNode{parent: n, pos: pos})
	if a.nodes[n].kids == nil {
		a.nodes[n].kids = map[int]int{}
	}
	a.nodes[n].kids[pos] = k
	a.nodes[n].order = append(a.nodes[n].order, k)
	return k
}

// path returns the positions from the root to node n.
func (a *pvAxis) path(n int) []int {
	var out []int
	for ; n != 0; n = a.nodes[n].parent {
		out = append(out, a.nodes[n].pos)
	}
	slices.Reverse(out)
	return out
}

func (a *pvAxis) descend(n int, path []int) (int, bool) {
	for _, pos := range path {
		var ok bool
		if n, ok = a.child(n, pos); !ok {
			return 0, false
		}
	}
	return n, true
}

// pvRun is the values of the items of a base field that stand side by side.
type pvRun struct {
	at                      map[int]int // item position to place
	values, running, sorted []float64
}

type pvRunKey struct {
	columns          bool
	parent, other, d int
	below            string
	function         PivotFunction
}

type pvModel struct {
	c        *pvCache
	t        *pvTable
	used     []int // the fields on an axis
	columns  []int // the cache fields summarised
	measures []*pvMeasure
	byField  map[int]*pvMeasure
	runs     map[pvRunKey]*pvRun
	records  []pvRecord
	rows     pvAxis
	cols     pvAxis
	cells    map[[2]int][]pvStat
	defects  []string // codes of what could not be applied
}

func (m *pvModel) defect(code string) {
	if !slices.Contains(m.defects, code) {
		m.defects = append(m.defects, code)
	}
}

func (m *pvModel) column(field int) int {
	i := slices.Index(m.columns, field)
	if i < 0 {
		i = len(m.columns)
		m.columns = append(m.columns, field)
	}
	return i
}

func (m *pvModel) measure(field, depth int) *pvMeasure {
	if out := m.byField[field]; out != nil {
		return out
	}
	f := m.c.fields[field]
	if f.formula == "" {
		out := &pvMeasure{column: m.column(field)}
		m.byField[field] = out
		return out
	}
	out := &pvMeasure{column: -1}
	if depth < 4 {
		out.formula = compilePivotFormula(f.formula, func(name string) (int, bool) {
			i := m.c.field(name)
			return i, i >= 0 && i != field
		})
	}
	if out.formula == nil {
		m.defect("xlsx.pivot-calculated-field-unreadable")
		return out
	}
	for _, ref := range out.formula.refs {
		out.parts = append(out.parts, m.measure(ref, depth+1))
	}
	if depth == 0 {
		m.byField[field] = out
	}
	return out
}

func (s *pvMeasure) result(stats []pvStat, f PivotFunction) pvResult {
	if s.column >= 0 {
		return stats[s.column].result(f)
	}
	if s.formula == nil {
		return pvResult{err: "#NAME?"}
	}
	values := make(pvNames, len(s.parts))
	for i, p := range s.parts {
		values[i] = p.result(stats, PivotSum)
	}
	return s.formula.eval(values)
}

func newPivotModel(c *pvCache, t *pvTable) (*pvModel, error) {
	m := &pvModel{c: c, t: t, cells: map[[2]int][]pvStat{}, byField: map[int]*pvMeasure{}, runs: map[pvRunKey]*pvRun{}}
	for _, i := range t.rows {
		if i >= 0 {
			m.rows.fields = append(m.rows.fields, i)
		}
	}
	for _, i := range t.cols {
		if i >= 0 {
			m.cols.fields = append(m.cols.fields, i)
		}
	}
	m.used = append(append([]int(nil), m.rows.fields...), m.cols.fields...)
	for _, p := range t.pages {
		m.used = append(m.used, p.field)
	}
	for _, d := range t.data {
		m.measures = append(m.measures, m.measure(d.field, 0))
	}
	m.gather()
	m.filterLabels()
	m.calculatedItems()
	m.filterValues()
	return m, m.summarise()
}

// gather takes the records that the hidden items and page fields leave.
func (m *pvModel) gather() {
	positions := make([][]int, len(m.used))
	only := make([]int, len(m.used))
	for u, i := range m.used {
		positions[u] = m.t.positions(m.c, i)
		only[u] = -1
		for _, p := range m.t.pages {
			if p.field == i && p.item != nil {
				only[u] = slices.IndexFunc(m.t.fields[i].items, func(it pvItem) bool { return it.key == *p.item })
			}
		}
	}
next:
	for r := range m.c.records {
		rec := pvRecord{keys: make([]int32, len(m.used))}
		for u, i := range m.used {
			at := m.c.layoutIndex(i, r, 0)
			if at < 0 || int(at) >= len(positions[u]) {
				continue next
			}
			p := positions[u][at]
			if p < 0 || only[u] >= 0 && p != only[u] || only[u] < 0 && m.t.fields[i].items[p].hidden {
				continue next
			}
			rec.keys[u] = int32(p)
		}
		rec.values = make([]pvValue, len(m.columns))
		for k, i := range m.columns {
			if f := m.c.fields[i]; r < len(f.data) {
				rec.values[k] = f.items[f.data[r]]
			} else if g := m.c.layoutIndex(i, r, 0); g >= 0 {
				rec.values[k] = f.layoutItems()[g]
			} else {
				rec.values[k] = pvValue{kind: pvBlank}
			}
		}
		m.records = append(m.records, rec)
	}
}

func (m *pvModel) itemLabel(field, pos int) string {
	it := m.t.fields[field].items[pos]
	for i := 0; i+1 < len(it.attrs); i += 2 {
		if it.attrs[i] == "n" {
			return it.attrs[i+1]
		}
	}
	return m.itemValue(field, it.key).label(m.c.ctx)
}

// itemValue is the value of an item as the cache spells it.
func (m *pvModel) itemValue(field int, key pvValue) pvValue {
	for _, v := range m.c.fields[field].layoutItems() {
		if v.key() == key {
			return v
		}
	}
	return key
}

func labelTest(kind, label, a, b string) (keep, known bool) {
	label, a, b = strings.ToLower(label), strings.ToLower(a), strings.ToLower(b)
	switch kind {
	case "captionEqual":
		return label == a, true
	case "captionNotEqual":
		return label != a, true
	case "captionBeginsWith":
		return strings.HasPrefix(label, a), true
	case "captionNotBeginsWith":
		return !strings.HasPrefix(label, a), true
	case "captionEndsWith":
		return strings.HasSuffix(label, a), true
	case "captionNotEndsWith":
		return !strings.HasSuffix(label, a), true
	case "captionContains":
		return strings.Contains(label, a), true
	case "captionNotContains":
		return !strings.Contains(label, a), true
	case "captionGreaterThan":
		return label > a, true
	case "captionGreaterThanOrEqual":
		return label >= a, true
	case "captionLessThan":
		return label < a, true
	case "captionLessThanOrEqual":
		return label <= a, true
	case "captionBetween":
		return label >= a && label <= b, true
	case "captionNotBetween":
		return label < a || label > b, true
	}
	return false, false
}

func valueTest(kind string, v, a, b float64) (keep, known bool) {
	switch kind {
	case "valueEqual":
		return v == a, true
	case "valueNotEqual":
		return v != a, true
	case "valueGreaterThan":
		return v > a, true
	case "valueGreaterThanOrEqual":
		return v >= a, true
	case "valueLessThan":
		return v < a, true
	case "valueLessThanOrEqual":
		return v <= a, true
	case "valueBetween":
		return v >= a && v <= b, true
	case "valueNotBetween":
		return v < a || v > b, true
	}
	return false, false
}

func (m *pvModel) filterLabels() {
	for _, f := range m.t.filters {
		u := slices.Index(m.used, f.field)
		o := f.options
		if strings.HasPrefix(o.Type, "value") || o.Type == "count" || o.Type == "percent" || o.Type == "sum" {
			continue
		}
		if _, known := labelTest(o.Type, "", "", ""); !known {
			m.defect("xlsx.pivot-filter-not-applied")
			continue
		}
		if u < 0 {
			continue
		}
		m.records = slices.DeleteFunc(m.records, func(r pvRecord) bool {
			keep, _ := labelTest(o.Type, m.itemLabel(f.field, int(r.keys[u])), o.Value, o.Value2)
			return !keep
		})
	}
}

// filterValues applies the filters that compare the totals of items, among the
// items that share their outer items.
func (m *pvModel) filterValues() {
	for _, f := range m.t.filters {
		o := f.options
		top := o.Type == "count" || o.Type == "percent" || o.Type == "sum"
		if !top && !strings.HasPrefix(o.Type, "value") {
			continue
		}
		a, err := strconv.ParseFloat(strings.TrimSpace(o.Value), 64)
		b, _ := strconv.ParseFloat(strings.TrimSpace(o.Value2), 64)
		if !top {
			if _, known := valueTest(o.Type, 0, 0, 0); !known {
				err = strconv.ErrSyntax
			}
		}
		u := slices.Index(m.used, f.field)
		if err != nil || f.data >= len(m.measures) {
			m.defect("xlsx.pivot-filter-not-applied")
			continue
		}
		if u < 0 {
			continue
		}
		// The outer fields of the same axis.
		var outer []int
		for _, axis := range []*pvAxis{&m.rows, &m.cols} {
			if level := slices.Index(axis.fields, f.field); level >= 0 {
				for _, g := range axis.fields[:level] {
					outer = append(outer, slices.Index(m.used, g))
				}
			}
		}
		type group struct {
			parent string
			item   int32
		}
		parent := func(r pvRecord) string {
			var b []byte
			for _, o := range outer {
				b = append(strconv.AppendInt(b, int64(r.keys[o]), 10), ',')
			}
			return string(b)
		}
		stats := map[group][]pvStat{}
		var order []group
		for _, r := range m.records {
			k := group{parent(r), r.keys[u]}
			s := stats[k]
			if s == nil {
				s = make([]pvStat, len(m.columns))
				stats[k] = s
				order = append(order, k)
			}
			for i := range s {
				s[i].add(r.values[i])
			}
		}
		keep := map[group]bool{}
		value := func(k group) float64 { return m.measures[f.data].result(stats[k], m.t.data[f.data].function).n }
		if !top {
			for _, k := range order {
				keep[k], _ = valueTest(o.Type, value(k), a, b)
			}
		} else {
			byParent := map[string][]group{}
			for _, k := range order {
				byParent[k.parent] = append(byParent[k.parent], k)
			}
			for _, list := range byParent {
				slices.SortStableFunc(list, func(x, y group) int {
					if o.Bottom {
						return cmp.Compare(value(x), value(y))
					}
					return cmp.Compare(value(y), value(x))
				})
				total := 0.0
				for _, k := range list {
					total += value(k)
				}
				sum := 0.0
				for n, k := range list {
					var in bool
					switch o.Type {
					case "count":
						// Ties with the last one in come too.
						in = float64(n) < a || n > 0 && keep[list[n-1]] && value(k) == value(list[n-1])
					case "percent":
						in = sum < total*a/100
					default:
						in = sum < a
					}
					keep[k] = in
					sum += value(k)
				}
			}
		}
		m.records = slices.DeleteFunc(m.records, func(r pvRecord) bool { return !keep[group{parent(r), r.keys[u]}] })
	}
}

// calculatedItems adds, for every combination of the other fields, a record
// for each calculated item: its values are the formula over the sums of the
// items it names.
func (m *pvModel) calculatedItems() {
	for _, ci := range m.c.calcItems {
		u := slices.Index(m.used, ci.field)
		if u < 0 || ci.item >= len(m.c.fields[ci.field].items) {
			continue
		}
		items := m.t.fields[ci.field].items
		own := slices.IndexFunc(items, func(it pvItem) bool { return it.key == m.c.fields[ci.field].items[ci.item].key() })
		if own < 0 || items[own].hidden {
			continue
		}
		formula := compilePivotFormula(ci.formula, func(name string) (int, bool) {
			for p := range items {
				if p != own && strings.EqualFold(m.itemLabel(ci.field, p), name) {
					return p, true
				}
			}
			return 0, false
		})
		if formula == nil {
			m.defect("xlsx.pivot-calculated-item-unreadable")
			continue
		}
		groups := map[string]map[int32][]pvStat{}
		keys := map[string][]int32{}
		var order []string
		for _, r := range m.records {
			var b []byte
			for i, k := range r.keys {
				if i != u {
					b = append(strconv.AppendInt(b, int64(k), 10), ',')
				}
			}
			k := string(b)
			if groups[k] == nil {
				groups[k] = map[int32][]pvStat{}
				keys[k] = r.keys
				order = append(order, k)
			}
			s := groups[k][r.keys[u]]
			if s == nil {
				s = make([]pvStat, len(m.columns))
				groups[k][r.keys[u]] = s
			}
			for i := range s {
				s[i].add(r.values[i])
			}
		}
		for _, k := range order {
			rec := pvRecord{keys: slices.Clone(keys[k]), values: make([]pvValue, len(m.columns))}
			rec.keys[u] = int32(own)
			for i := range m.columns {
				values := make(pvNames, len(formula.refs))
				for j, p := range formula.refs {
					if s := groups[k][int32(p)]; s != nil {
						values[j] = s[i].result(PivotSum)
					}
				}
				if v := formula.eval(values); v.err != "" {
					rec.values[i] = pvValue{kind: pvError, text: v.err}
				} else {
					rec.values[i] = pvValue{kind: pvNumber, num: v.n}
				}
			}
			m.records = append(m.records, rec)
		}
	}
}

// summarise builds the trees of the row and column paths and the sums of
// every crossing of their nodes.
func (m *pvModel) summarise() error {
	m.rows.nodes, m.cols.nodes = []pvNode{{}}, []pvNode{{}}
	rowAt, colAt := []int{0}, []int{0}
	work := 0
	if int64(len(m.records))*int64(len(m.rows.fields)+1)*int64(len(m.cols.fields)+1) > maxPivotWork {
		return &diag.LimitError{Limit: "PivotRecords", Max: maxPivotWork}
	}
	for _, r := range m.records {
		rowAt, colAt = rowAt[:1], colAt[:1]
		for _, i := range m.rows.fields {
			rowAt = append(rowAt, m.rows.add(rowAt[len(rowAt)-1], int(r.keys[slices.Index(m.used, i)])))
		}
		for _, i := range m.cols.fields {
			colAt = append(colAt, m.cols.add(colAt[len(colAt)-1], int(r.keys[slices.Index(m.used, i)])))
		}
		for _, row := range rowAt {
			for _, col := range colAt {
				s := m.cells[[2]int{row, col}]
				if s == nil {
					if work += max(1, len(m.columns)); work > maxPivotCells*2 {
						return &diag.LimitError{Limit: "PivotCells", Max: maxPivotCells}
					}
					s = make([]pvStat, len(m.columns))
					m.cells[[2]int{row, col}] = s
				}
				for i := range s {
					s[i].add(r.values[i])
				}
			}
		}
	}
	m.order(&m.rows, false)
	m.order(&m.cols, true)
	return nil
}

// order puts the children of every node in the order of their field.
func (m *pvModel) order(a *pvAxis, columns bool) {
	var walk func(n, level int)
	walk = func(n, level int) {
		if level >= len(a.fields) {
			return
		}
		f := m.t.fields[a.fields[level]]
		kids := a.nodes[n].order
		slices.SortFunc(kids, func(x, y int) int { return cmp.Compare(a.nodes[x].pos, a.nodes[y].pos) })
		if f.sortData >= 0 && f.sortData < len(m.t.data) {
			value := func(k int) float64 {
				at := [2]int{k, 0}
				if columns {
					at = [2]int{0, k}
				}
				return m.measures[f.sortData].result(m.cells[at], m.t.data[f.sortData].function).n
			}
			slices.SortStableFunc(kids, func(x, y int) int {
				if f.sort == PivotDescending {
					return cmp.Compare(value(y), value(x))
				}
				return cmp.Compare(value(x), value(y))
			})
		}
		for _, k := range kids {
			walk(k, level+1)
		}
	}
	walk(0, 0)
}

// plain is the value of a data field where a row node crosses a column node.
func (m *pvModel) plain(row, col, d int, function PivotFunction) (pvResult, bool) {
	stats := m.cells[[2]int{row, col}]
	if stats == nil {
		return pvResult{}, false
	}
	if function == "" {
		function = m.t.data[d].function
	}
	return m.measures[d].result(stats, function), true
}

// value is what a data field shows there, its "show values as" applied.
// function, when set, is that of a custom subtotal.
func (m *pvModel) value(row, col, d int, function PivotFunction) (pvResult, bool) {
	v, ok := m.plain(row, col, d, function)
	data := &m.t.data[d]
	if !ok || v.err != "" || data.show == ShowNormal {
		return v, ok
	}
	over := func(row, col int) (pvResult, bool) {
		w, ok := m.plain(row, col, d, function)
		return divide(v.n, w), ok
	}
	switch data.show {
	case ShowPercentOfTotal:
		return over(0, 0)
	case ShowPercentOfRow:
		return over(row, 0)
	case ShowPercentOfColumn:
		return over(0, col)
	case ShowIndex:
		all, _ := m.plain(0, 0, d, function)
		r, _ := m.plain(row, 0, d, function)
		c, _ := m.plain(0, col, d, function)
		return divide(float64(v.n*all.n), pvResult{n: float64(r.n * c.n)}), true
	case ShowPercentOfParentRow:
		return over(m.rows.nodes[row].parent, col)
	case ShowPercentOfParentColumn:
		return over(row, m.cols.nodes[col].parent)
	}
	// The rest run along the base field.
	axis, node, columns := &m.rows, row, false
	level := slices.Index(axis.fields, data.baseField)
	if level < 0 {
		axis, node, columns = &m.cols, col, true
		level = slices.Index(axis.fields, data.baseField)
	}
	path := axis.path(node)
	if level < 0 || level >= len(path) {
		return pvResult{}, false
	}
	parent, _ := axis.descend(0, path[:level])
	cross := func(n int) (int, int) {
		if columns {
			return row, n
		}
		return n, col
	}
	if data.show == ShowPercentOfParent {
		n, _ := axis.descend(0, path[:level+1])
		return over(cross(n))
	}
	key := pvRunKey{columns: columns, parent: parent, d: d, function: function, other: row}
	if !columns {
		key.other = col
	}
	for _, pos := range path[level+1:] {
		key.below += strconv.Itoa(pos) + ","
	}
	run := m.runs[key]
	if run == nil {
		run = &pvRun{at: map[int]int{}}
		total := 0.0
		for _, kid := range axis.nodes[parent].order {
			x := 0.0
			if n, ok := axis.descend(kid, path[level+1:]); ok {
				r, c := cross(n)
				if w, ok := m.plain(r, c, d, function); ok {
					x = w.n
				}
			}
			total += x
			run.at[axis.nodes[kid].pos] = len(run.values)
			run.values, run.running = append(run.values, x), append(run.running, total)
		}
		run.sorted = slices.Clone(run.values)
		slices.Sort(run.sorted)
		m.runs[key] = run
	}
	at, ok := run.at[path[level]]
	if !ok {
		return pvResult{}, false
	}
	values := run.values
	switch data.show {
	case ShowRunningTotal:
		return pvResult{n: run.running[at]}, true
	case ShowPercentRunningTotal:
		return divide(run.running[at], pvResult{n: run.running[len(values)-1]}), true
	case ShowRankAscending:
		below, _ := slices.BinarySearch(run.sorted, v.n)
		return pvResult{n: float64(below + 1)}, true
	case ShowRankDescending:
		above, _ := slices.BinarySearch(run.sorted, math.Nextafter(v.n, math.Inf(1)))
		return pvResult{n: float64(len(values) - above + 1)}, true
	}
	other := -1
	switch data.baseItem {
	case pivotPrevious:
		other = at - 1
	case pivotNext:
		other = at + 1
	default:
		if data.baseKey != nil {
			pos := slices.IndexFunc(m.t.fields[data.baseField].items, func(it pvItem) bool { return it.key == *data.baseKey })
			if i, ok := run.at[pos]; ok {
				other = i
			}
		}
	}
	if other < 0 || other >= len(values) {
		return pvResult{}, false
	}
	from := values[other]
	switch {
	case data.show == ShowPercent:
		return divide(v.n, pvResult{n: from}), true
	case other == at:
		return pvResult{}, false
	case data.show == ShowDifference:
		return pvResult{n: v.n - from}, true
	case data.show == ShowPercentDifference:
		return divide(v.n-from, pvResult{n: from}), true
	}
	return v, true
}

func divide(a float64, b pvResult) pvResult {
	switch {
	case b.err != "":
		return b
	case b.n == 0:
		return pvResult{err: "#DIV/0!"}
	}
	return pvResult{n: a / b.n}
}
