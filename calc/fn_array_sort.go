package calc

import (
	"math"
	"slices"
)

// SORT, SORTBY and UNIQUE.

func init() {
	register(
		Function{Name: "SORT", MinArgs: 1, MaxArgs: 4, Params: []ArgKind{ArgArray, ArgArray, ArgArray, ArgScalar}, Eval: sortFunc},
		Function{Name: "SORTBY", MinArgs: 2, MaxArgs: 254, Params: []ArgKind{ArgArray}, Eval: sortBy},
		Function{Name: "UNIQUE", MinArgs: 1, MaxArgs: 3, Params: []ArgKind{ArgArray, ArgScalar, ArgScalar}, Eval: unique},
	)
}

// orderValues orders two elements for sorting: the order of the comparison
// operators, reversed when descending, with blanks last either way.
func orderValues(a, b Value, descending bool) int {
	switch {
	case a.kind == KindBlank && b.kind == KindBlank:
		return 0
	case a.kind == KindBlank:
		return 1
	case b.kind == KindBlank:
		return -1
	}
	n := Compare(a, b)
	if descending {
		return -n
	}
	return n
}

// flagArgument reads an optional logical argument, FALSE when left out.
func flagArgument(args []Value, i int) (bool, ErrorCode) {
	if i >= len(args) || args[i].missing {
		return false, 0
	}
	return ToBool(args[i])
}

// wholeArgument reads a number and drops its fraction.
func (c *Call) wholeArgument(v Value) (int, ErrorCode) {
	f, code := c.Number(v)
	if code != 0 {
		return 0, code
	}
	// Anything this large is beyond every size the callers allow.
	return int(max(min(math.Trunc(f), 1<<40), -(1 << 40))), 0
}

// wholeList reads an argument that may be a number or an array of them. An
// argument left out gives the fallback.
func (c *Call) wholeList(args []Value, i, fallback int) ([]int, ErrorCode) {
	if i >= len(args) || args[i].missing {
		return []int{fallback}, 0
	}
	a := asArray(args[i])
	c.Step(len(a.data))
	out := make([]int, len(a.data))
	for k, v := range a.data {
		n, code := c.wholeArgument(v)
		if code != 0 {
			return nil, code
		}
		out[k] = n
	}
	return out, 0
}

// axis views the rows of an array, or its columns, as the things to reorder.
type sortAxis struct {
	a    *Array
	cols bool
}

func (x sortAxis) length() int {
	if x.cols {
		return x.a.cols
	}
	return x.a.rows
}

func (x sortAxis) width() int {
	if x.cols {
		return x.a.rows
	}
	return x.a.cols
}

func (x sortAxis) at(i, k int) Value {
	if x.cols {
		i, k = k, i
	}
	return x.a.data[i*x.a.cols+k]
}

// pick builds the array of the chosen rows or columns, in that order.
func (c *Call) pick(x sortAxis, order []int) Value {
	rows, cols := len(order), x.width()
	if x.cols {
		rows, cols = cols, rows
	}
	out := c.NewArray(rows, cols)
	if out == nil {
		return ErrorValue(ErrorCalc)
	}
	for r := range rows {
		for k := range cols {
			i, j := r, k
			if x.cols {
				j = order[k]
			} else {
				i = order[r]
			}
			out.data[r*cols+k] = x.a.data[i*x.a.cols+j]
		}
	}
	return ArrayValue(out)
}

// ordered returns 0..n-1 stably sorted by compare.
func (c *Call) ordered(n int, compare func(i, j int) int) []int {
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int {
		c.step(1)
		return compare(i, j)
	})
	return order
}

func sortFunc(c *Call, args []Value) Value {
	byCol, code := flagArgument(args, 3)
	if code != 0 {
		return ErrorValue(code)
	}
	x := sortAxis{asArray(args[0]), byCol}
	keys, code := c.wholeList(args, 1, 1)
	if code != 0 {
		return ErrorValue(code)
	}
	directions, code := c.wholeList(args, 2, 1)
	if code != 0 {
		return ErrorValue(code)
	}
	if len(directions) != 1 && len(directions) != len(keys) || len(keys) > x.width() {
		return ErrorValue(ErrorValueError)
	}
	for _, k := range keys {
		if k < 1 || k > x.width() {
			return ErrorValue(ErrorValueError)
		}
	}
	for _, d := range directions {
		if d != 1 && d != -1 {
			return ErrorValue(ErrorValueError)
		}
	}
	return c.pick(x, c.ordered(x.length(), func(i, j int) int {
		for n, k := range keys {
			d := directions[min(n, len(directions)-1)]
			if r := orderValues(x.at(i, k-1), x.at(j, k-1), d < 0); r != 0 {
				return r
			}
		}
		return 0
	}))
}

// sortBy sorts the rows of an array by columns of keys, or its columns by rows
// of keys. A single value as keys orders nothing.
func sortBy(c *Call, args []Value) Value {
	src := asArray(args[0])
	type key struct {
		values     []Value
		descending bool
	}
	var keys []key
	orientation := 0 // 1 sorts rows, 2 sorts columns
	for i := 1; i < len(args); i += 2 {
		by := asArray(args[i])
		direction := 1
		if i+1 < len(args) && !args[i+1].missing {
			if args[i+1].kind == KindArray {
				return ErrorValue(ErrorValueError)
			}
			n, code := c.wholeArgument(args[i+1])
			if code != 0 {
				return ErrorValue(code)
			}
			direction = n
		}
		if direction != 1 && direction != -1 {
			return ErrorValue(ErrorValueError)
		}
		var this int
		switch {
		case len(by.data) == 1:
			continue
		case by.cols == 1 && by.rows == src.rows:
			this = 1
		case by.rows == 1 && by.cols == src.cols:
			this = 2
		}
		if this == 0 || orientation != 0 && this != orientation {
			return ErrorValue(ErrorValueError)
		}
		orientation = this
		keys = append(keys, key{by.data, direction < 0})
	}
	x := sortAxis{src, orientation == 2}
	return c.pick(x, c.ordered(x.length(), func(i, j int) int {
		for _, k := range keys {
			if r := orderValues(k.values[i], k.values[j], k.descending); r != 0 {
				return r
			}
		}
		return 0
	}))
}

// sameElement is the equality of UNIQUE and of grouping: values of one kind
// that compare equal.
func sameElement(a, b Value) bool { return a.kind == b.kind && Compare(a, b) == 0 }

func unique(c *Call, args []Value) Value {
	byCol, code := flagArgument(args, 1)
	if code != 0 {
		return ErrorValue(code)
	}
	once, code := flagArgument(args, 2)
	if code != 0 {
		return ErrorValue(code)
	}
	x := sortAxis{asArray(args[0]), byCol}
	compare := func(i, j int) int {
		for k := range x.width() {
			a, b := x.at(i, k), x.at(j, k)
			if r := orderValues(a, b, false); r != 0 {
				return r
			}
			// A blank and 0 compare equal but are not the same.
			if a.kind != b.kind {
				return int(a.kind) - int(b.kind)
			}
		}
		return 0
	}
	order := c.ordered(x.length(), compare)
	var keep []int
	for start := 0; start < len(order); {
		end := start + 1
		for end < len(order) && compare(order[start], order[end]) == 0 {
			end++
		}
		if !once || end == start+1 {
			keep = append(keep, order[start])
		}
		start = end
	}
	if len(keep) == 0 {
		return ErrorValue(ErrorCalc)
	}
	slices.Sort(keep)
	return c.pick(x, keep)
}
