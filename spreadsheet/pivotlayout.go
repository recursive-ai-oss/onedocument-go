package spreadsheet

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
)

// The cells a pivot table shows, in the compact, outline and tabular forms.

// pvLine is a row of the data area, or a column of it.
type pvLine struct {
	node    int   // of the axis tree
	items   []int // per level of the axis: item positions, or the data field
	data    int   // the data field it shows, or -1
	kind    string
	total   PivotFunction // of a custom subtotal
	valued  bool
	labels  []pvLabel
	ownData bool // the data field is named by the line itself
}

// pvLabel is a caption a line carries: for rows at is a column of the label
// area, for columns a header row.
type pvLabel struct {
	at     int
	value  pvValue
	indent int
}

type pvCell struct {
	value  pvValue
	indent int
	format int    // number format id of a value
	code   string // or its code
}

// pvView is a table laid out: cells relative to the top left of its body.
type pvView struct {
	cells              map[[2]int]pvCell
	rows, cols         []pvLine
	height, width      int
	firstHeader        int
	firstRow, firstCol int // of the data area
	labelColumn        []int
	pageCells          map[[2]int]pvCell // relative to the top left of the page area
	pageRows, pageCols int
}

func (m *pvModel) compactAt(field int) bool {
	if field == pivotDataPseudo {
		return m.t.compact
	}
	return m.t.fields[field].compact
}

func (m *pvModel) outlineAt(field int) bool {
	if field == pivotDataPseudo {
		return m.t.outline
	}
	return m.t.fields[field].outline
}

func textValue(s string) pvValue { return pvValue{kind: pvText, text: s} }

// labelValue is what the cell naming an item holds.
func (m *pvModel) labelValue(field, pos int) pvValue {
	v := m.itemValue(field, m.t.fields[field].items[pos].key)
	switch l := m.itemLabel(field, pos); {
	case l != v.label(m.c.ctx) || v.kind == pvBlank:
		return textValue(l)
	}
	return v
}

// lines builds the rows or columns of the data area, without the values.
func (m *pvModel) lines(columns bool) ([]pvLine, error) {
	t := m.t
	axis, tree := t.rows, &m.rows
	grand := t.grandRow
	if columns {
		axis, tree, grand = t.cols, &m.cols, t.grandCol
	}
	many := len(t.data) > 1
	var out []pvLine
	limit := false
	emit := func(l pvLine) {
		if len(out) >= maxPivotCells/4 {
			limit = true
			return
		}
		out = append(out, l)
	}
	// labelAt is where the label of a level goes.
	at := m.labelColumns()
	labelAt := func(level int) int {
		if columns {
			return level
		}
		return at[level]
	}
	indentAt := func(level int) int {
		n := 0
		for i := 0; !columns && i < level; i++ {
			if at[i] == at[level] {
				n++
			}
		}
		return n * max(1, t.indent)
	}
	var walk func(level, node, data, real int, items []int, pending []pvLabel)
	walk = func(level, node, data, real int, items []int, pending []pvLabel) {
		if limit {
			return
		}
		field := axis[level]
		last := level == len(axis)-1
		var count int
		if field == pivotDataPseudo {
			count = len(t.data)
		} else {
			count = len(tree.nodes[node].order)
		}
		dataBelow := !last && slices.Contains(axis[level+1:], pivotDataPseudo)
		deeper := !last && slices.ContainsFunc(axis[level+1:], func(i int) bool { return i >= 0 })
		for n := range count {
			next, pos, d, depth := node, n, data, real
			var label pvLabel
			if field == pivotDataPseudo {
				d = n
				label = pvLabel{labelAt(level), textValue(t.data[n].caption(m.c)), indentAt(level)}
			} else {
				next = tree.nodes[node].order[n]
				pos, depth = tree.nodes[next].pos, real+1
				label = pvLabel{labelAt(level), m.labelValue(field, pos), indentAt(level)}
			}
			here := append(slices.Clone(items), pos)
			var labels []pvLabel
			if n == 0 {
				labels = slices.Clone(pending)
			}
			labels = append(labels, label)
			named := field == pivotDataPseudo || many && d >= 0
			line := pvLine{node: next, items: here, data: d, kind: "data", valued: true, ownData: named}
			dataKnown := d >= 0 || !dataBelow
			collapsed := field >= 0 && deeper && dataKnown && t.fields[field].items[pos].collapsed
			if last || collapsed {
				line.labels = labels
				emit(line)
				continue
			}
			var totals []PivotFunction
			if field >= 0 && deeper {
				f := t.fields[field]
				totals = f.funcs
				if len(totals) == 0 && f.defaultSubtotal {
					totals = []PivotFunction{""}
				}
			}
			// The automatic subtotal may share the line of the label.
			beside := !columns && field >= 0 && m.outlineAt(field) && t.fields[field].top && dataKnown &&
				len(totals) == 1 && totals[0] == ""
			if !columns && m.outlineAt(field) {
				line.labels, line.valued = labels, beside
				emit(line)
				walk(level+1, next, d, depth, here, nil)
			} else {
				walk(level+1, next, d, depth, here, labels)
			}
			if beside {
				continue
			}
			for _, fn := range totals {
				word, kind := "Total", "default"
				if fn != "" {
					word, kind = pivotFunctionWords[fn], subtotalItem(fn)
				}
				name := m.itemLabel(field, pos)
				total := pvLine{node: next, items: here, data: d, kind: kind, total: fn, valued: true}
				if dataKnown {
					total.labels = []pvLabel{{labelAt(level), textValue(name + " " + word), indentAt(level)}}
					emit(total)
					continue
				}
				for k := range t.data {
					l := total
					l.data, l.ownData = k, true
					l.labels = []pvLabel{{labelAt(level), textValue(name + " " + t.data[k].caption(m.c)), indentAt(level)}}
					emit(l)
				}
			}
		}
	}
	if len(axis) == 0 {
		return []pvLine{{data: -1, kind: "data", valued: true}}, nil
	}
	walk(0, 0, -1, 0, nil, nil)
	if grand && len(tree.fields) > 0 {
		caption := t.grandCaption
		if caption == "" {
			caption = "Grand Total"
		}
		if many && slices.Contains(axis, pivotDataPseudo) {
			for k := range t.data {
				emit(pvLine{data: k, kind: "grand", valued: true, ownData: true,
					labels: []pvLabel{{0, textValue("Total " + t.data[k].caption(m.c)), 0}}})
			}
		} else {
			emit(pvLine{data: -1, kind: "grand", valued: true, labels: []pvLabel{{0, textValue(caption), 0}}})
		}
	}
	if limit {
		return nil, &diag.LimitError{Limit: "PivotCells", Max: maxPivotCells}
	}
	return out, nil
}

// labelColumns gives the column of the label area each row level is in:
// compact fields share theirs with the next.
func (m *pvModel) labelColumns() []int {
	out := make([]int, len(m.t.rows))
	column := 0
	for i, f := range m.t.rows {
		out[i] = column
		if !m.compactAt(f) {
			column++
		}
	}
	return out
}

func (m *pvModel) fieldCaption(i int) string {
	if i == pivotDataPseudo {
		if m.t.dataCaption != "" {
			return m.t.dataCaption
		}
		return "Values"
	}
	if c := m.t.fields[i].caption; c != "" {
		return c
	}
	return m.c.fields[i].name
}

// dataFormat is the number format of the values of a data field.
func (m *pvModel) dataFormat(d int) (int, string) {
	data := m.t.data[d]
	if data.numFmt != 0 {
		return data.numFmt, ""
	}
	switch data.show {
	case ShowNormal, ShowDifference, ShowRunningTotal, ShowIndex, ShowRankAscending, ShowRankDescending:
		return 0, ""
	}
	return 10, ""
}

// layout lays the table out.
func (m *pvModel) layout() (*pvView, error) {
	t := m.t
	v := &pvView{cells: map[[2]int]pvCell{}, pageCells: map[[2]int]pvCell{}}
	var err error
	if v.rows, err = m.lines(false); err != nil {
		return nil, err
	}
	if v.cols, err = m.lines(true); err != nil {
		return nil, err
	}
	v.labelColumn = m.labelColumns()
	realCols := len(m.cols.fields) > 0
	labels := 0
	switch {
	case len(t.rows) > 0:
		labels = v.labelColumn[len(t.rows)-1] + 1
	case realCols:
		labels = 1
	}
	header := 1
	if realCols {
		header = 1 + len(t.cols)
	}
	v.firstRow, v.firstCol = header, labels
	if realCols || len(t.data) == 1 {
		v.firstHeader = 1
	}
	v.height, v.width = header+len(v.rows), labels+len(v.cols)
	if int64(v.height)*int64(v.width) > maxPivotCells {
		return nil, &diag.LimitError{Limit: "PivotCells", Max: maxPivotCells}
	}
	put := func(r, c int, value pvValue, indent int) {
		if value.kind == pvText && value.text == "" {
			return
		}
		v.cells[[2]int{r, c}] = pvCell{value: value, indent: indent}
		v.height, v.width = max(v.height, r+1), max(v.width, c+1)
	}
	if realCols {
		if len(t.data) == 1 {
			put(0, 0, textValue(t.data[0].caption(m.c)), 0)
		}
		if first := t.cols[0]; m.compactAt(first) && first != pivotDataPseudo {
			caption := t.colCaption
			if caption == "" {
				caption = "Column Labels"
			}
			put(0, labels, textValue(caption), 0)
		} else {
			for i, f := range t.cols {
				put(0, labels+i, textValue(m.fieldCaption(f)), 0)
			}
		}
	}
	// The captions of the row labels.
	done := map[int]bool{}
	for i, f := range t.rows {
		c := v.labelColumn[i]
		if done[c] {
			continue
		}
		done[c] = true
		caption := m.fieldCaption(f)
		if m.compactAt(f) && f != pivotDataPseudo {
			if caption = t.rowCaption; caption == "" {
				caption = "Row Labels"
			}
		}
		put(header-1, c, textValue(caption), 0)
	}
	for j, col := range v.cols {
		c := labels + j
		if realCols {
			for _, l := range col.labels {
				put(1+l.at, c, l.value, 0)
			}
			continue
		}
		d := col.data
		if d < 0 && len(t.data) == 1 {
			d = 0
		}
		if d >= 0 {
			put(0, c, textValue(t.data[d].caption(m.c)), 0)
		}
	}
	for i, row := range v.rows {
		r := header + i
		for _, l := range row.labels {
			put(r, l.at, l.value, l.indent)
		}
		if len(t.rows) == 0 && labels > 0 && len(t.data) == 1 {
			put(r, 0, textValue(t.data[0].caption(m.c)), 0)
		}
		if !row.valued || len(t.data) == 0 {
			continue
		}
		for j, col := range v.cols {
			d := row.data
			if d < 0 {
				d = col.data
			}
			if d < 0 {
				if len(t.data) > 1 {
					continue
				}
				d = 0
			}
			total := row.total
			if total == "" {
				total = col.total
			}
			result, ok := m.value(row.node, col.node, d, total)
			cell := pvCell{}
			switch {
			case !ok:
				if m.cells[[2]int{row.node, col.node}] != nil || !t.showMissing || t.missing == "" {
					continue
				}
				cell.value = textValue(t.missing)
			case result.err != "":
				cell.value = pvValue{kind: pvError, text: result.err}
			default:
				cell.value = pvValue{kind: pvNumber, num: result.n}
				cell.format, cell.code = m.dataFormat(d)
			}
			v.cells[[2]int{r, labels + j}] = cell
		}
	}
	// A table with no columns of values still has its width.
	v.width = max(v.width, 1)
	m.layoutPages(v)
	return v, nil
}

func (m *pvModel) layoutPages(v *pvView) {
	t := m.t
	n := len(t.pages)
	if n == 0 {
		return
	}
	per := n
	if t.wrap > 0 {
		per = min(t.wrap, n)
	}
	for i, p := range t.pages {
		r, c := i, 0
		if t.wrap > 0 {
			if t.overThenDown {
				r, c = i/per, i%per
			} else {
				r, c = i%per, i/per
			}
		}
		v.pageRows, v.pageCols = max(v.pageRows, r+1), max(v.pageCols, c+1)
		label := textValue("(All)")
		hidden := slices.ContainsFunc(t.fields[p.field].items, func(it pvItem) bool { return it.hidden })
		chosen := -1
		if p.item != nil {
			chosen = slices.IndexFunc(t.fields[p.field].items, func(it pvItem) bool { return it.key == *p.item })
		}
		switch {
		case chosen >= 0:
			label = m.labelValue(p.field, chosen)
		case hidden:
			label = textValue("(Multiple Items)")
		}
		v.pageCells[[2]int{r, 3 * c}] = pvCell{value: textValue(m.fieldCaption(p.field))}
		v.pageCells[[2]int{r, 3*c + 1}] = pvCell{value: label}
	}
}

// lineItems renders rowItems or colItems (18.10.1.84 i).
func (m *pvModel) lineItems(name string, lines []pvLine) *elem {
	out := el(name).num("count", len(lines))
	var last []int
	for _, l := range lines {
		i := el("i")
		if l.kind != "data" {
			i.set("t", l.kind)
		}
		members := l.items
		if l.kind == "grand" {
			members = []int{0}
		}
		repeated := 0
		if l.kind == "data" {
			for repeated < len(members)-1 && repeated < len(last) && members[repeated] == last[repeated] {
				repeated++
			}
		}
		if repeated > 0 {
			i.num("r", repeated)
		}
		if l.ownData && l.data > 0 {
			i.num("i", l.data)
		}
		for _, x := range members[repeated:] {
			e := el("x")
			if x != 0 {
				e.set("v", strconv.Itoa(x))
			}
			i.add(e)
		}
		out.add(i)
		last = l.items
	}
	return out
}

// pageLabel is the text of a value as filters and formulas name it.
func (m *pvModel) matches(field, pos int, item Value) bool {
	v := m.itemValue(field, m.t.fields[field].items[pos].key)
	label := m.itemLabel(field, pos)
	switch item.Type {
	case Number:
		if v.kind == pvNumber || v.kind == pvDate {
			return v.num == item.Number
		}
		return label == strconv.FormatFloat(item.Number, 'g', 15, 64)
	case Bool:
		return v.kind == pvBool && (v.num != 0) == item.Bool
	}
	return strings.EqualFold(label, item.Text)
}
