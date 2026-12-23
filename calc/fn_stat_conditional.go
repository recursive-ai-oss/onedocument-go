package calc

import "unicode/utf8"

// Conditional counts, sums, averages and extremes, and COUNTBLANK. The ranges
// they test are read a block at a time, so that whole columns cost what they
// hold and no more.

func init() {
	pairs := []ArgKind{ArgAny, ArgScalar}
	valueFirst := []ArgKind{ArgAny, ArgAny, ArgScalar}
	ifArgs := []ArgKind{ArgAny, ArgScalar, ArgAny}
	register(
		Function{Name: "COUNTIF", MinArgs: 2, MaxArgs: 2, Params: pairs, HandlesErrors: true, Eval: countIfs},
		Function{Name: "COUNTIFS", MinArgs: 2, MaxArgs: 254, Params: pairs, Repeat: 2, HandlesErrors: true, Eval: countIfs},
		Function{Name: "SUMIF", MinArgs: 2, MaxArgs: 3, Params: ifArgs, HandlesErrors: true, Eval: singleIf(sumIfs)},
		Function{Name: "AVERAGEIF", MinArgs: 2, MaxArgs: 3, Params: ifArgs, HandlesErrors: true, Eval: singleIf(averageIfs)},
		Function{Name: "SUMIFS", MinArgs: 3, MaxArgs: 255, Params: valueFirst, Repeat: 2, HandlesErrors: true, Eval: valueIfs(sumIfs)},
		Function{Name: "AVERAGEIFS", MinArgs: 3, MaxArgs: 255, Params: valueFirst, Repeat: 2, HandlesErrors: true, Eval: valueIfs(averageIfs)},
		Function{Name: "MAXIFS", MinArgs: 3, MaxArgs: 253, Params: valueFirst, Repeat: 2, HandlesErrors: true, Eval: valueIfs(maxIfs)},
		Function{Name: "MINIFS", MinArgs: 3, MaxArgs: 253, Params: valueFirst, Repeat: 2, HandlesErrors: true, Eval: valueIfs(minIfs)},
		Function{Name: "COUNTBLANK", MinArgs: 1, MaxArgs: 1, Params: []ArgKind{ArgAny}, Eval: countBlank},
	)
}

// conditionRange is a range of a conditional function and its source.
type conditionRange struct {
	area Area
	res  Resolver
}

// conditionRange accepts a reference to one area; these functions do not take
// arrays.
func (c *Call) conditionRange(v Value) (conditionRange, ErrorCode) {
	if v.kind == KindError {
		return conditionRange{}, v.code
	}
	areas := v.Areas()
	if len(areas) != 1 {
		return conditionRange{}, ErrorValueError
	}
	res, ok := c.resolverFor(areas[0])
	if !ok {
		return conditionRange{}, ErrorRef
	}
	if c.e.observer != nil {
		c.e.observer.Read(c.at, areas[0])
	}
	return conditionRange{areas[0], res}, 0
}

type placedValue struct {
	row, col int // offsets within the range
	value    Value
}

// blockRows is how many rows of a range are held at once.
const blockRows = 1024

// visitRange calls visit for the non-blank cells of a range in row order. The
// resolver is not in the middle of a visit of its own at that moment, so visit
// may read other cells.
func (c *Call) visitRange(r conditionRange, visit func(row, col int, v Value)) {
	last := r.area.Row2
	if c.e.extent != nil && r.area.Book == "" {
		rows, _ := c.e.extent.Extent(r.area.Sheet)
		last = min(last, rows)
	}
	var block []placedValue
	for first := r.area.Row1; first <= last; first += blockRows {
		part := r.area
		part.Row1, part.Row2 = first, min(first+blockRows-1, last)
		block = block[:0]
		c.step(1)
		limit := c.e.maxSteps - c.steps
		r.res.Cells(part, func(row, col int, v Value) bool {
			// A limit is raised after the resolver returns, not through it.
			block = append(block, placedValue{row - r.area.Row1, col - r.area.Column1, v})
			return len(block) <= limit
		})
		c.step(len(block))
		for _, p := range block {
			visit(p.row, p.col, p.value)
		}
	}
}

// cellIn reads the cell at an offset within a range. An offset that leaves the
// sheet, as a resized sum range can, is blank.
func (c *Call) cellIn(r conditionRange, row, col int) Value {
	row, col = row+r.area.Row1, col+r.area.Column1
	if row > MaxRows || col > MaxColumns {
		return Value{}
	}
	c.step(1)
	return r.res.Cell(Cell{Sheet: r.area.Sheet, Row: row, Column: col})
}

type condition struct {
	in conditionRange
	cr criterion
}

// conditions reads pairs of a range and a criterion. All ranges must have the
// given shape, or that of the first one when rows is 0.
const maxCriterion = 255

func (c *Call) conditions(args []Value, rows, cols int) ([]condition, ErrorCode) {
	if len(args)%2 != 0 {
		return nil, ErrorValueError
	}
	// Excel takes no criterion of text longer than this.
	for i := 1; i < len(args); i += 2 {
		if args[i].kind == KindText && utf8.RuneCountInString(args[i].str) > maxCriterion {
			return nil, ErrorValueError
		}
	}
	list := make([]condition, len(args)/2)
	for i := range list {
		in, code := c.conditionRange(args[2*i])
		if code != 0 {
			return nil, code
		}
		if rows == 0 {
			rows, cols = in.area.Rows(), in.area.Columns()
		}
		if in.area.Rows() != rows || in.area.Columns() != cols {
			return nil, ErrorValueError
		}
		list[i] = condition{in, c.criterion(args[2*i+1])}
	}
	return list, 0
}

// meets reports whether the position satisfies every condition but the one at
// index skip.
func (c *Call) meets(list []condition, skip, row, col int) bool {
	for i := range list {
		if i != skip && !list[i].cr.matches(c, c.cellIn(list[i].in, row, col)) {
			return false
		}
	}
	return true
}

func countIfs(c *Call, args []Value) Value {
	list, code := c.conditions(args, 0, 0)
	if code != 0 {
		return ErrorValue(code)
	}
	n := 0
	// A condition that blank cells fail narrows the positions to visit to the
	// cells its range holds.
	for i := range list {
		if list[i].cr.matches(c, Value{}) {
			continue
		}
		c.visitRange(list[i].in, func(row, col int, v Value) {
			if list[i].cr.matches(c, v) && c.meets(list, i, row, col) {
				n++
			}
		})
		return NumberValue(float64(n))
	}
	// Otherwise every position counts unless some cell there fails.
	type position struct{ row, col int }
	failed := map[position]bool{}
	for i := range list {
		c.visitRange(list[i].in, func(row, col int, v Value) {
			if !list[i].cr.matches(c, v) {
				failed[position{row, col}] = true
			}
		})
	}
	a := list[0].in.area
	return NumberValue(float64(a.Rows()*a.Columns() - len(failed)))
}

// matching feeds visit the numbers of values at the positions that satisfy
// every condition. TRUE and FALSE are left out, as Excel leaves them, whatever
// the reference pages of SUMIFS and AVERAGEIFS say. An error value at such a
// position is returned.
func (c *Call) matching(values conditionRange, list []condition, visit func(float64)) ErrorCode {
	var failed ErrorCode
	c.visitRange(values, func(row, col int, v Value) {
		if failed != 0 || (v.kind != KindNumber && v.kind != KindError) || !c.meets(list, -1, row, col) {
			return
		}
		if v.kind == KindError {
			failed = v.code
			return
		}
		visit(v.num)
	})
	return failed
}

type aggregateIfs func(c *Call, values conditionRange, list []condition) Value

// singleIf adapts an aggregate to range, criterion and an optional range of
// values, of which only the top left corner counts.
func singleIf(aggregate aggregateIfs) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		list, code := c.conditions(args[:2], 0, 0)
		if code != 0 {
			return ErrorValue(code)
		}
		values := list[0].in
		if len(args) > 2 && !args[2].missing {
			if args[2].kind == KindError {
				return args[2]
			}
			areas := args[2].Areas()
			if len(areas) != 1 {
				return ErrorValue(ErrorValueError)
			}
			a, shape := areas[0], values.area
			a.Row2 = min(a.Row1+shape.Rows()-1, MaxRows)
			a.Column2 = min(a.Column1+shape.Columns()-1, MaxColumns)
			if values, code = c.conditionRange(ReferenceValue(a)); code != 0 {
				return ErrorValue(code)
			}
		}
		return aggregate(c, values, list)
	}
}

// valueIfs adapts an aggregate to a range of values followed by pairs.
func valueIfs(aggregate aggregateIfs) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		values, code := c.conditionRange(args[0])
		if code != 0 {
			return ErrorValue(code)
		}
		list, code := c.conditions(args[1:], values.area.Rows(), values.area.Columns())
		if code != 0 {
			return ErrorValue(code)
		}
		return aggregate(c, values, list)
	}
}

func sumIfs(c *Call, values conditionRange, list []condition) Value {
	total := 0.0
	if code := c.matching(values, list, func(f float64) { total = addSnapped(total, f) }); code != 0 {
		return ErrorValue(code)
	}
	return NumberValue(total)
}

func averageIfs(c *Call, values conditionRange, list []condition) Value {
	total, n := 0.0, 0
	if code := c.matching(values, list, func(f float64) { total = addSnapped(total, f); n++ }); code != 0 {
		return ErrorValue(code)
	}
	if n == 0 {
		return ErrorValue(ErrorDiv0)
	}
	return NumberValue(total / float64(n))
}

func maxIfs(c *Call, values conditionRange, list []condition) Value {
	best, found := 0.0, false
	if code := c.matching(values, list, func(f float64) {
		if !found || f > best {
			best, found = f, true
		}
	}); code != 0 {
		return ErrorValue(code)
	}
	return NumberValue(best)
}

func minIfs(c *Call, values conditionRange, list []condition) Value {
	best, found := 0.0, false
	if code := c.matching(values, list, func(f float64) {
		if !found || f < best {
			best, found = f, true
		}
	}); code != 0 {
		return ErrorValue(code)
	}
	return NumberValue(best)
}

// countBlank counts the cells of a range that hold nothing or empty text.
func countBlank(c *Call, args []Value) Value {
	v := args[0]
	if v.kind == KindError {
		return v
	}
	if v.kind != KindReference {
		return ErrorValue(ErrorValueError)
	}
	n := 0
	for _, a := range v.Areas() {
		in, code := c.conditionRange(ReferenceValue(a))
		if code != 0 {
			return ErrorValue(code)
		}
		n += a.Rows() * a.Columns()
		c.visitRange(in, func(_, _ int, x Value) {
			if x.kind != KindText || x.str != "" {
				n--
			}
		})
	}
	return NumberValue(float64(n))
}
