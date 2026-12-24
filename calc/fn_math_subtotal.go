package calc

import "slices"

// SUBTOTAL and AGGREGATE.

// SubtotalResolver tells SUBTOTAL and AGGREGATE which cells to leave out.
// Without it nothing is hidden and no cell holds a subtotal.
type SubtotalResolver interface {
	// RowHidden reports whether a row is hidden by hand and whether a filter
	// hides it.
	RowHidden(sheet string, row int) (byHand, byFilter bool)
	// IsSubtotal reports whether the formula of a cell is itself a SUBTOTAL
	// or an AGGREGATE, whose value is not counted again.
	IsSubtotal(c Cell) bool
}

// skip says what an aggregation leaves out of a range. filtered leaves out the
// rows a filter hides, as SUBTOTAL always does; hidden those and the rows hidden
// by hand. AGGREGATE drops either only with its options 1, 3, 5 and 7.
type skip struct {
	filtered, hidden, nested, errors bool
}

// visible calls visit for the cells of the references that are not skipped.
// Arguments that are no references are visited as they are.
func (c *Call) visible(args []Value, s skip, visit func(Value)) ErrorCode {
	res, _ := c.e.res.(SubtotalResolver)
	for _, a := range args {
		switch a.kind {
		case KindError:
			return a.code
		case KindReference:
		default:
			c.Each(a, func(v Value) bool { visit(v); return true })
			continue
		}
		for _, area := range a.Areas() {
			r, code := c.conditionRange(ReferenceValue(area))
			if code != 0 {
				return code
			}
			c.visitRange(r, func(row, col int, v Value) {
				if res != nil && area.Book == "" {
					byHand, byFilter := res.RowHidden(area.Sheet, area.Row1+row)
					if byFilter && s.filtered || (byHand || byFilter) && s.hidden {
						return
					}
					if s.nested && res.IsSubtotal(Cell{Sheet: area.Sheet, Row: area.Row1 + row, Column: area.Column1 + col}) {
						return
					}
				}
				visit(v)
			})
		}
	}
	return 0
}

// summaries are functions 1 to 19 of AGGREGATE; SUBTOTAL has the first 11.
// Those from 14 take a second number.
var summaries = [...]func(x []float64) Value{
	1:  averageOf,
	2:  func(x []float64) Value { return NumberValue(float64(len(x))) },
	3:  nil, // COUNTA counts values, not numbers
	4:  maxOf,
	5:  minOf,
	6:  productOf,
	7:  func(x []float64) Value { return deviation(x, 1) },
	8:  func(x []float64) Value { return deviation(x, 0) },
	9:  func(x []float64) Value { return NumberValue(sumOf(x)) },
	10: func(x []float64) Value { return variance(x, 1) },
	11: func(x []float64) Value { return variance(x, 0) },
	12: median,
	13: mode,
}

func productOf(x []float64) Value {
	if len(x) == 0 {
		return NumberValue(0)
	}
	r := 1.0
	for _, v := range x {
		r = float64(r * v)
	}
	return NumberValue(r)
}

// summarize applies function n, from 1 to 13, to what is left of the
// references.
func (c *Call) summarize(n int, args []Value, s skip) Value {
	var x []float64
	count, failed := 0, ErrorCode(0)
	code := c.visible(args, s, func(v Value) {
		if v.kind == KindError && s.errors {
			return
		}
		if v.kind != KindBlank {
			count++
		}
		switch {
		case v.kind == KindNumber:
			x = append(x, v.num)
		case v.kind == KindError && failed == 0:
			failed = v.code
		}
	})
	switch {
	case code != 0:
		return ErrorValue(code)
	case n == 3:
		return NumberValue(float64(count))
	case n != 2 && failed != 0:
		return ErrorValue(failed)
	}
	return summaries[n](x)
}

func subtotal(c *Call, args []Value) Value {
	for _, a := range args[1:] {
		if a.kind == KindError {
			return a
		}
		if a.kind != KindReference {
			return ErrorValue(ErrorValueError)
		}
	}
	return c.Lift(func(n []Value) Value {
		f, code := c.Number(n[0])
		if code != 0 {
			return ErrorValue(code)
		}
		k := int(max(0, min(f, 200)))
		s := skip{filtered: true, nested: true}
		if k > 100 {
			k, s.hidden = k-100, true
		}
		if k < 1 || k > 11 {
			return ErrorValue(ErrorValueError)
		}
		return c.summarize(k, args[1:], s)
	}, args[0])
}

func aggregate(c *Call, args []Value) Value {
	var head [2]int
	for i := range head {
		f, code := c.Number(c.operand(args[i]))
		if code != 0 {
			return ErrorValue(code)
		}
		head[i] = int(max(-1, min(f, 200)))
	}
	n, option := head[0], head[1]
	if n < 1 || n > 19 || option < 0 || option > 7 {
		return ErrorValue(ErrorValueError)
	}
	s := skip{
		nested: option < 4,
		hidden: option&1 != 0,
		errors: option&2 != 0,
	}
	if n <= 13 {
		for _, a := range args[2:] {
			if a.kind != KindReference && a.kind != KindError || threeDimensional(a) {
				return ErrorValue(ErrorValueError)
			}
		}
		return c.summarize(n, args[2:], s)
	}
	if len(args) != 4 {
		return ErrorValue(ErrorValueError)
	}
	if threeDimensional(args[2]) {
		return ErrorValue(ErrorValueError)
	}
	var x []float64
	failed := ErrorCode(0)
	code := c.visible(args[2:3], s, func(v Value) {
		switch {
		case v.kind == KindNumber:
			x = append(x, v.num)
		case v.kind == KindError && !s.errors && failed == 0:
			failed = v.code
		}
	})
	if code = cmpError(code, failed); code != 0 {
		return ErrorValue(code)
	}
	slices.Sort(x)
	// Under implicit intersection a range written as k gives one cell, even
	// among arrays.
	if args[3].kind == KindReference && c.e.legacy && !c.entered {
		args[3] = c.intersect(args[3])
	}
	return c.Lift(func(a []Value) Value {
		k, code := c.Number(a[0])
		if code != 0 {
			return ErrorValue(code)
		}
		switch n {
		case 14:
			return kth(x, k, true)
		case 15:
			return kth(x, k, false)
		case 16:
			return percentile(x, k, false)
		case 17:
			return quartile(x, k, false)
		case 18:
			return percentile(x, k, true)
		}
		return quartile(x, k, true)
	}, args[3])
}

// threeDimensional reports a reference across sheets, which AGGREGATE
// refuses where SUBTOTAL takes it.
func threeDimensional(v Value) bool {
	areas := v.Areas()
	for _, a := range areas {
		if a.Sheet != areas[0].Sheet {
			return true
		}
	}
	return false
}

func cmpError(a, b ErrorCode) ErrorCode {
	if a != 0 {
		return a
	}
	return b
}

func init() {
	register(
		Function{Name: "SUBTOTAL", MinArgs: 2, MaxArgs: 255, Params: []ArgKind{ArgAny}, Eval: subtotal},
		Function{Name: "AGGREGATE", MinArgs: 3, MaxArgs: 255, Params: []ArgKind{ArgAny}, Eval: aggregate},
	)
}
