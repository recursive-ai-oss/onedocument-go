package calc

import (
	"slices"
	"strconv"
	"strings"
)

// GROUPBY, PIVOTBY and PERCENTOF.

func init() {
	// The last two kinds of GROUPBY and PIVOTBY are all flags and vectors.
	a, f := ArgArray, ArgAny
	register(
		Function{Name: "GROUPBY", MinArgs: 3, MaxArgs: 8, Params: []ArgKind{a, a, f, a}, Eval: groupBy},
		Function{Name: "PIVOTBY", MinArgs: 4, MaxArgs: 11, Params: []ArgKind{a, a, a, f, a}, Eval: pivotBy},
		Function{Name: "PERCENTOF", MinArgs: 2, MaxArgs: 2, Params: []ArgKind{f}, Eval: percentOf},
	)
}

// percentOf is SUM(subset)/SUM(all).
func percentOf(c *Call, args []Value) Value {
	var sum [2]float64
	for i := range sum {
		if code := c.Numbers(args[i:i+1], func(f float64) { sum[i] = addSnapped(sum[i], f) }); code != 0 {
			return ErrorValue(code)
		}
	}
	if sum[1] == 0 {
		return ErrorValue(ErrorDiv0)
	}
	return NumberValue(sum[0] / sum[1])
}

// aggregator is one of the functions that summarise a group.
type groupFunc struct {
	l    *Lambda
	name string
	two  bool // it also takes the values its result is relative to
}

// aggregators reads the function argument. across tells whether several
// functions make columns, as opposed to rows.
func aggregators(v Value) (list []groupFunc, across bool, failed Value) {
	l := v.Lambda()
	if l == nil {
		if v.kind == KindError {
			return nil, false, v
		}
		return nil, false, ErrorValue(ErrorValueError)
	}
	set, across := l.set, l.across
	if set == nil {
		set, across = []*Lambda{l}, true
	}
	for _, l := range set {
		a := groupFunc{l: l, name: "CUSTOM"}
		switch {
		case l.builtin != nil:
			a.name = l.builtin.Name
			a.two = l.builtin.MinArgs == 2
		default:
			a.two = len(l.params)-l.optional == 2
		}
		n := 1
		if a.two {
			n = 2
		}
		if !l.takes(n) {
			return nil, false, ErrorValue(ErrorValueError)
		}
		list = append(list, a)
	}
	return list, across, Value{}
}

// table is the data of a grouping: its columns, without headers and the rows
// the filter removes.
type groupTable struct {
	columns [][]Value
	names   []Value
}

// groupInput is what GROUPBY and PIVOTBY share: the key fields of one or two
// axes, the values, and the functions.
type groupInput struct {
	keys      []groupTable // the row fields and, for PIVOTBY, the column fields
	values    groupTable
	functions []groupFunc
	across    bool
	show      bool // field names are part of the result
	rows      int  // data rows
}

// flagValue reads an optional whole number. Of an array the first element
// counts.
func (c *Call) flagValue(args []Value, i, fallback int) (int, ErrorCode) {
	if i >= len(args) || args[i].missing {
		return fallback, 0
	}
	return c.wholeArgument(asArray(args[i]).data[0])
}

// groupData reads the arrays of the key axes (the first n arguments), the
// values and the function after them, the field headers argument at head and
// the filter array at filter.
func (c *Call) groupData(args []Value, n, head, filter int) (*groupInput, Value) {
	arrays := make([]*Array, n+1)
	for i := range arrays {
		arrays[i] = asArray(args[i])
		if arrays[i].rows != arrays[0].rows {
			return nil, ErrorValue(ErrorValueError)
		}
	}
	functions, across, failed := aggregators(args[n+1])
	if functions == nil {
		return nil, failed
	}
	mode, code := c.flagValue(args, head, -1)
	if code != 0 {
		return nil, ErrorValue(code)
	}
	values := arrays[n]
	total := values.rows
	// Without being told, a text above a number is a header.
	detected := total > 1 && values.data[0].kind == KindText && values.data[values.cols].kind == KindNumber
	var headed, show bool
	switch mode {
	case -1:
		headed = detected
		// They are shown only where several functions stand side by side.
		show = detected && across && len(functions) > 1
	case 0:
	case 1:
		headed = true
	case 2:
		show = true
	case 3:
		headed, show = true, true
	default:
		return nil, ErrorValue(ErrorValueError)
	}
	first := 0
	if headed {
		first = 1
	}
	var include *Array
	if filter < len(args) && !args[filter].missing {
		include = asArray(args[filter])
		if include.rows != 1 && include.cols != 1 || len(include.data) != total && len(include.data) != total-first {
			return nil, ErrorValue(ErrorValueError)
		}
	}
	var keep []int
	for r := first; r < total; r++ {
		c.step(1)
		if include != nil {
			i := r
			if len(include.data) != total {
				i = r - first
			}
			ok, code := ToBool(include.data[i])
			if code != 0 {
				return nil, ErrorValue(code)
			}
			if !ok {
				continue
			}
		}
		keep = append(keep, r)
	}
	if len(keep) == 0 {
		return nil, ErrorValue(ErrorCalc)
	}
	read := func(a *Array, generated string) groupTable {
		var t groupTable
		c.step(a.cols * len(keep))
		for k := range a.cols {
			column := make([]Value, len(keep))
			for i, r := range keep {
				column[i] = a.data[r*a.cols+k]
			}
			name := TextValue(generated + " " + strconv.Itoa(k+1))
			if headed {
				name = a.data[k]
			}
			t.columns = append(t.columns, column)
			t.names = append(t.names, name)
		}
		return t
	}
	in := &groupInput{functions: functions, across: across, show: show, rows: len(keep)}
	for i, a := range arrays[:n] {
		generated := "Row Field"
		if i == 1 {
			generated = "Column Field"
		}
		in.keys = append(in.keys, read(a, generated))
	}
	in.values = read(values, "Value")
	return in, Value{}
}

// paired says that functions side by side are as many as the value columns:
// each then summarises one column.
func (in *groupInput) paired() bool {
	return in.across && len(in.functions) > 1 && len(in.functions) == len(in.values.columns)
}

// outputs is the number of results for one group: every function over every
// value column, or one for each pair.
func (in *groupInput) outputs() int {
	if in.paired() {
		return len(in.functions)
	}
	return len(in.functions) * len(in.values.columns)
}

// wide and deep split the outputs of a group into the columns of one of its
// lines and the lines.
func (in *groupInput) wide() int {
	if in.across {
		return in.outputs()
	}
	return len(in.values.columns)
}

func (in *groupInput) deep() int {
	if in.across {
		return 1
	}
	return len(in.functions)
}

// output returns the function and value column of result i, counted function
// by function.
func (in *groupInput) output(i int) (groupFunc, []Value) {
	if in.paired() {
		return in.functions[i], in.values.columns[i]
	}
	n := len(in.values.columns)
	return in.functions[i/n], in.values.columns[i%n]
}

// aggregate calls one function on the values of the rows, relative to the
// values of the total rows when it takes two.
func (c *Call) aggregate(f groupFunc, column []Value, rows, total []int) Value {
	gather := func(rows []int) Value {
		if len(rows) == 0 {
			return ErrorValue(ErrorCalc)
		}
		a := c.NewArray(len(rows), 1)
		for i, r := range rows {
			a.data[i] = column[r]
		}
		return ArrayValue(a)
	}
	args := []Value{gather(rows)}
	if f.two {
		args = append(args, gather(total))
	}
	v := c.Value(c.Invoke(f.l, args...))
	// Even an array of one element is refused.
	if v.kind == KindArray || v.kind == KindLambda {
		return ErrorValue(ErrorValueError)
	}
	return v
}

// group is the rows that share the first fields of an axis.
type groupNode struct {
	parent *groupNode
	id     int
	level  int // number of fields that are shared
	rows   []int
	kids   []*groupNode
}

// line is a row, or column, of the result on one axis.
type groupLine struct {
	g     *groupNode
	total bool // a subtotal or the grand total
}

// grouping is one axis: the tree of groups and the lines it shows.
type groupAxis struct {
	fields groupTable
	root   *groupNode
	lines  []groupLine
	path   [][]int // for each data row, the groups it belongs to
	depth  int     // total depth: the sign says whether totals come first
}

// sortKeys reads a sort order: column numbers of the fields, then of the
// results, negative for descending.
func (c *Call) sortKeys(args []Value, i, columns int) ([]int, ErrorCode) {
	if i >= len(args) || args[i].missing {
		return nil, 0
	}
	keys, code := c.wholeList(args, i, 0)
	if code != 0 {
		return nil, code
	}
	for _, k := range keys {
		if k == 0 || max(k, -k) > columns {
			return nil, ErrorValueError
		}
	}
	if len(keys) > columns {
		return nil, ErrorValueError
	}
	return keys, 0
}

// group builds the axis of the fields. depthArg and sortArg are the positions
// of its total depth and sort order; flat sorts each field on its own instead
// of within the field before it.
func (c *Call) groupNode(in *groupInput, fields groupTable, args []Value, depthArg, sortArg int, flat bool) (*groupAxis, Value) {
	n := len(fields.columns)
	depth, code := c.flagValue(args, depthArg, 1)
	if code != 0 {
		return nil, ErrorValue(code)
	}
	if max(depth, -depth) > n || flat && max(depth, -depth) > 1 {
		return nil, ErrorValue(ErrorValueError)
	}
	keys, code := c.sortKeys(args, sortArg, n+in.outputs())
	if code != 0 {
		return nil, ErrorValue(code)
	}
	g := &groupAxis{fields: fields, depth: depth, path: make([][]int, in.rows)}
	all := make([]int, in.rows)
	for i := range all {
		all[i] = i
	}
	g.root = &groupNode{rows: all}
	groups := []*groupNode{g.root}
	for i := range g.path {
		g.path[i] = []int{0}
	}
	// Split level by level, which also gives each group ascending order.
	for i := 0; i < len(groups); i++ {
		parent := groups[i]
		if parent.level == n {
			continue
		}
		column := fields.columns[parent.level]
		rows := slices.Clone(parent.rows)
		slices.SortStableFunc(rows, func(a, b int) int {
			c.step(1)
			return orderValues(column[a], column[b], false)
		})
		for start := 0; start < len(rows); {
			end := start + 1
			for end < len(rows) && sameElement(column[rows[start]], column[rows[end]]) {
				end++
			}
			kid := &groupNode{parent: parent, id: len(groups), level: parent.level + 1, rows: slices.Clone(rows[start:end])}
			// Keep the data's order within a group.
			slices.Sort(kid.rows)
			for _, r := range kid.rows {
				g.path[r] = append(g.path[r], kid.id)
			}
			c.step(len(kid.rows))
			parent.kids = append(parent.kids, kid)
			groups = append(groups, kid)
			start = end
		}
	}

	// The results that the sort order names, computed once for each group.
	cache := map[[2]int]Value{}
	result := func(x *groupNode, output int) Value {
		key := [2]int{x.id, output}
		v, ok := cache[key]
		if !ok {
			f, column := in.output(output)
			v = c.aggregate(f, column, x.rows, all)
			cache[key] = v
		}
		return v
	}
	key := func(x *groupNode, level int) Value {
		for x.level > level {
			x = x.parent
		}
		return fields.columns[level-1][x.rows[0]]
	}
	// compare orders two groups by the keys that apply: those of the given
	// field (any field when level is 0) and those of results.
	compare := func(a, b *groupNode, level int) int {
		for _, k := range keys {
			column, descending := max(k, -k), k < 0
			var r int
			switch {
			case column > n:
				r = orderValues(result(a, column-n-1), result(b, column-n-1), descending)
			case level == 0 || level == column:
				r = orderValues(key(a, column), key(b, column), descending)
			}
			if r != 0 {
				return r
			}
		}
		return 0
	}

	wanted := max(depth, -depth)
	total := func(x *groupNode) {
		g.lines = append(g.lines, groupLine{x, true})
	}
	var walk func(x *groupNode)
	walk = func(x *groupNode) {
		if x.level == n {
			g.lines = append(g.lines, groupLine{g: x})
			return
		}
		// A total of x: the grand total, or a subtotal within the depth.
		shown := x.level < wanted
		if shown && depth < 0 {
			total(x)
		}
		if !flat {
			slices.SortStableFunc(x.kids, func(a, b *groupNode) int { return compare(a, b, a.level) })
		}
		for _, k := range x.kids {
			walk(k)
		}
		if shown && depth > 0 {
			total(x)
		}
	}
	walk(g.root)
	if flat {
		var leaves []groupLine
		start, end := 0, len(g.lines)
		if wanted > 0 {
			if depth < 0 {
				start = 1
			} else {
				end--
			}
		}
		leaves = g.lines[start:end]
		slices.SortStableFunc(leaves, func(a, b groupLine) int { return compare(a.g, b.g, 0) })
	}
	return g, Value{}
}

// label returns what the i'th header cell of a line shows.
func (g *groupAxis) label(l groupLine, i int) Value {
	if i < l.g.level {
		return g.fields.columns[i][l.g.rows[0]]
	}
	if l.total && l.g.level == 0 && i == 0 {
		if max(g.depth, -g.depth) > 1 {
			return TextValue("Grand Total")
		}
		return TextValue("Total")
	}
	return TextValue("")
}

// sheet is the result being filled in.
type groupSheet struct{ *Array }

func (s groupSheet) set(r, k int, v Value) { s.data[r*s.cols+k] = v }

func (c *Call) newSheet(rows, cols int) (groupSheet, ErrorCode) {
	if rows > MaxRows || cols > MaxColumns {
		return groupSheet{}, ErrorValueError
	}
	s := groupSheet{c.NewArray(rows, cols)}
	for i := range s.data {
		s.data[i] = TextValue("")
	}
	return s, 0
}

// groupBy is GROUPBY(row_fields, values, function, [field_headers],
// [total_depth], [sort_order], [filter_array], [field_relationship]).
func groupBy(c *Call, args []Value) Value {
	in, failed := c.groupData(args, 1, 3, 6)
	if in == nil {
		return failed
	}
	relationship, code := c.flagValue(args, 7, 0)
	if code != 0 {
		return ErrorValue(code)
	}
	if relationship != 0 && relationship != 1 {
		return ErrorValue(ErrorValueError)
	}
	rows, failed := c.groupNode(in, in.keys[0], args, 4, 5, relationship == 1)
	if rows == nil {
		return failed
	}
	fields := len(rows.fields.columns)
	labels := fields
	if in.deep() > 1 {
		labels++
	}
	head := 0
	if in.across && len(in.functions) > 1 {
		head++
	}
	if in.show {
		head++
	}
	out, code := c.newSheet(head+len(rows.lines)*in.deep(), labels+in.wide())
	if code != 0 {
		return ErrorValue(code)
	}
	r := 0
	if in.across && len(in.functions) > 1 {
		for k := range in.wide() {
			f, _ := in.output(k)
			out.set(r, labels+k, TextValue(f.name))
		}
		r++
	}
	if in.show {
		for i, name := range rows.fields.names {
			out.set(r, i, name)
		}
		for k := range in.wide() {
			out.set(r, labels+k, in.values.names[k%len(in.values.names)])
		}
		r++
	}
	all := rows.root.rows
	for _, l := range rows.lines {
		for d := range in.deep() {
			for i := range fields {
				out.set(r, i, rows.label(l, i))
			}
			if in.deep() > 1 {
				out.set(r, fields, TextValue(in.functions[d].name))
			}
			for k := range in.wide() {
				f, column := in.output(d*in.wide() + k)
				out.set(r, labels+k, c.aggregate(f, column, l.g.rows, all))
			}
			r++
		}
	}
	return ArrayValue(out.Array)
}

// pivotBy is PIVOTBY(row_fields, col_fields, values, function,
// [field_headers], [row_total_depth], [row_sort_order], [col_total_depth],
// [col_sort_order], [filter_array], [relative_to]).
func pivotBy(c *Call, args []Value) Value {
	in, failed := c.groupData(args, 2, 4, 9)
	if in == nil {
		return failed
	}
	relative, code := c.flagValue(args, 10, 0)
	if code != 0 {
		return ErrorValue(code)
	}
	if relative < 0 || relative > 4 {
		return ErrorValue(ErrorValueError)
	}
	rows, failed := c.groupNode(in, in.keys[0], args, 5, 6, false)
	if rows == nil {
		return failed
	}
	cols, failed := c.groupNode(in, in.keys[1], args, 7, 8, false)
	if cols == nil {
		return failed
	}
	rowFields, colFields := len(rows.fields.columns), len(cols.fields.columns)
	labels := rowFields
	if in.deep() > 1 {
		labels++
	}
	names := in.across && len(in.functions) > 1
	head := colFields
	if names {
		head++
	}
	if in.show {
		head += 2
	}
	wide := in.wide()
	if len(cols.lines) > MaxColumns/wide {
		return ErrorValue(ErrorValueError)
	}
	out, code := c.newSheet(head+len(rows.lines)*in.deep(), labels+len(cols.lines)*wide)
	if code != 0 {
		return ErrorValue(code)
	}
	r := 0
	if in.show {
		// Several column fields share one heading.
		name := cols.fields.names[0]
		if len(cols.fields.names) > 1 {
			joined := make([]string, len(cols.fields.names))
			for i, n := range cols.fields.names {
				s, code := c.Text(n)
				if code != 0 {
					return ErrorValue(code)
				}
				joined[i] = s
			}
			name = TextValue(strings.Join(joined, ", "))
		}
		if labels < out.cols {
			out.set(r, labels, name)
		}
		r++
	}
	for i := range colFields {
		for j, l := range cols.lines {
			for k := range wide {
				out.set(r, labels+j*wide+k, cols.label(l, i))
			}
		}
		r++
	}
	if names {
		for j := range cols.lines {
			for k := range wide {
				f, _ := in.output(k)
				out.set(r, labels+j*wide+k, TextValue(f.name))
			}
		}
		r++
	}
	if in.show {
		for i, name := range rows.fields.names {
			out.set(r, i, name)
		}
		for k := labels; k < out.cols; k++ {
			out.set(r, k, in.values.names[(k-labels)%wide%len(in.values.names)])
		}
		r++
	}

	// The rows of each row group, split by the column group they are in.
	buckets := map[*groupNode]map[int][]int{}
	bucket := func(x *groupNode) map[int][]int {
		b, ok := buckets[x]
		if !ok {
			b = map[int][]int{}
			for _, row := range x.rows {
				c.step(len(cols.path[row]))
				for _, id := range cols.path[row] {
					b[id] = append(b[id], row)
				}
			}
			buckets[x] = b
		}
		return b
	}
	up := func(x *groupNode) *groupNode {
		if x.parent != nil {
			return x.parent
		}
		return x
	}
	for _, rl := range rows.lines {
		for d := range in.deep() {
			for i := range rowFields {
				out.set(r, i, rows.label(rl, i))
			}
			if in.deep() > 1 {
				out.set(r, rowFields, TextValue(in.functions[d].name))
			}
			for j, cl := range cols.lines {
				cell := bucket(rl.g)[cl.g.id]
				if len(cell) == 0 {
					continue
				}
				var total []int
				switch relative {
				case 0:
					total = cl.g.rows
				case 1:
					total = rl.g.rows
				case 2:
					total = rows.root.rows
				case 3:
					total = bucket(rl.g)[up(cl.g).id]
				case 4:
					total = bucket(up(rl.g))[cl.g.id]
				}
				for k := range wide {
					f, column := in.output(d*wide + k)
					out.set(r, labels+j*wide+k, c.aggregate(f, column, cell, total))
				}
			}
			r++
		}
	}
	return ArrayValue(out.Array)
}
