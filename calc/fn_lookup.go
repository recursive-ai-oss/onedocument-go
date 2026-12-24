package calc

import "math"

func init() {
	register(
		Function{Name: "INDEX", MinArgs: 2, MaxArgs: 4, Params: []ArgKind{ArgAny, ArgScalar}, Eval: index},
		Function{Name: "MATCH", MinArgs: 2, MaxArgs: 3, Params: []ArgKind{ArgScalar, ArgAny, ArgScalar}, Eval: match},
		Function{Name: "XMATCH", MinArgs: 2, MaxArgs: 4, Params: []ArgKind{ArgScalar, ArgAny, ArgScalar}, Eval: xmatch},
		Function{Name: "XLOOKUP", MinArgs: 3, MaxArgs: 6, Params: []ArgKind{ArgScalar, ArgAny, ArgAny, ArgAny, ArgScalar, ArgScalar}, Eval: xlookup},
		Function{Name: "LOOKUP", MinArgs: 2, MaxArgs: 3, Params: []ArgKind{ArgScalar, ArgAny}, Eval: lookup},
		Function{Name: "VLOOKUP", MinArgs: 3, MaxArgs: 4, Params: []ArgKind{ArgScalar, ArgAny, ArgScalar}, Eval: tableLookup(false)},
		Function{Name: "HLOOKUP", MinArgs: 3, MaxArgs: 4, Params: []ArgKind{ArgScalar, ArgAny, ArgScalar}, Eval: tableLookup(true)},
		Function{Name: "ROWS", MinArgs: 1, MaxArgs: 1, Params: []ArgKind{ArgAny}, Eval: dimension(false)},
		Function{Name: "COLUMNS", MinArgs: 1, MaxArgs: 1, Params: []ArgKind{ArgAny}, Eval: dimension(true)},
	)
}

// integer reads an optional argument as a whole number.
func (c *Call) integer(args []Value, i int, fallback float64) (float64, ErrorCode) {
	if i >= len(args) || args[i].missing {
		return fallback, 0
	}
	f, code := c.Number(args[i])
	return math.Trunc(f), code
}

func dimension(columns bool) func(*Call, []Value) Value {
	return func(_ *Call, args []Value) Value {
		n := 1
		switch v := args[0]; v.kind {
		case KindError:
			return v
		case KindArray:
			n = v.Array().rows
			if columns {
				n = v.Array().cols
			}
		case KindReference:
			areas := v.Areas()
			if len(areas) != 1 {
				return ErrorValue(ErrorRef)
			}
			n = areas[0].Rows()
			if columns {
				n = areas[0].Columns()
			}
		}
		return NumberValue(float64(n))
	}
}

// index is INDEX(source, row, column, area). On a reference it returns a
// reference, so INDEX(A:A,2):A9 is a range.
func index(c *Call, args []Value) Value {
	src := args[0]
	if src.kind == KindError {
		return src
	}
	row, code := c.integer(args, 1, 0)
	if code != 0 {
		return ErrorValue(code)
	}
	col, code := c.integer(args, 2, 0)
	if code != 0 {
		return ErrorValue(code)
	}
	which, code := c.integer(args, 3, 1)
	if code != 0 {
		return ErrorValue(code)
	}
	var rows, cols int
	var area Area
	switch src.kind {
	case KindReference:
		areas := src.Areas()
		if which < 1 {
			return ErrorValue(ErrorValueError)
		}
		if which > float64(len(areas)) {
			return ErrorValue(ErrorRef)
		}
		area = areas[int(which)-1]
		rows, cols = area.Rows(), area.Columns()
	case KindArray:
		rows, cols = src.Array().rows, src.Array().cols
	default:
		rows, cols = 1, 1
	}
	// With one row, a single index picks the column.
	if len(args) == 2 && rows == 1 && cols > 1 {
		row, col = 1, row
	}
	// A block of rows and columns needs both indexes when it is a reference.
	if len(args) == 2 && src.kind == KindReference && rows > 1 && cols > 1 {
		return ErrorValue(ErrorRef)
	}
	if row < 0 || col < 0 || which < 1 {
		return ErrorValue(ErrorValueError)
	}
	if row > float64(rows) || col > float64(cols) {
		return ErrorValue(ErrorRef)
	}
	r, k := int(row), int(col)
	switch src.kind {
	case KindReference:
		if r > 0 {
			area.Row1 += r - 1
			area.Row2 = area.Row1
		}
		if k > 0 {
			area.Column1 += k - 1
			area.Column2 = area.Column1
		}
		return ReferenceValue(area)
	case KindArray:
		a := src.Array()
		switch {
		case r > 0 && k > 0:
			return a.data[(r-1)*cols+k-1]
		case r == 0 && k == 0:
			return src
		case r > 0:
			return ArrayValue(&Array{rows: 1, cols: cols, data: a.data[(r-1)*cols : r*cols]})
		}
		out := c.NewArray(rows, 1)
		for i := range rows {
			out.data[i] = a.data[i*cols+k-1]
		}
		return ArrayValue(out)
	}
	return src
}

// match is MATCH(value, list, type). Type 0 finds the first equal value and
// reads wildcards in text; type 1 searches an ascending list by halving, so
// on unsorted data it answers whatever the probes lead to; type -1 wants a
// descending list.
func match(c *Call, args []Value) Value {
	want := args[0]
	kind := 1.0
	if len(args) > 2 {
		var code ErrorCode
		if args[2].missing {
			kind = 0
		} else if kind, code = c.Number(args[2]); code != 0 {
			return ErrorValue(code)
		}
	}
	if want.kind == KindBlank {
		want = NumberValue(0)
	}
	// Under implicit intersection an expression can come down to one value,
	// which is no list to search.
	if k := args[1].kind; c.e.legacy && !c.entered && (k == KindNumber || k == KindText || k == KindBool) {
		return ErrorValue(ErrorNA)
	}
	b, code := c.block(args[1])
	if code != 0 {
		return ErrorValue(code)
	}
	list, ok := b.list(c)
	if !ok {
		return ErrorValue(ErrorNA)
	}
	var found int
	switch {
	case kind == 0:
		found = list.find(want)
	case kind > 0:
		found = list.ascending(want)
	default:
		found = list.descending(want)
	}
	if found < 0 {
		return ErrorValue(ErrorNA)
	}
	return NumberValue(float64(found + 1))
}

// tableLookup is VLOOKUP(value, table, column, approximate), and HLOOKUP when
// across: the table turned on its side.
func tableLookup(across bool) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		want := args[0]
		b, code := c.block(args[1])
		if code != 0 {
			return ErrorValue(code)
		}
		n, code := c.Number(args[2])
		if code != 0 {
			return ErrorValue(code)
		}
		approximate := true
		if len(args) > 3 {
			if approximate, code = ToBool(c.operand(args[3])); code != 0 {
				return ErrorValue(code)
			}
		}
		list := b.column(c, 0)
		if across {
			list = b.row(c, 0)
		}
		if want.kind == KindBlank {
			return ErrorValue(ErrorNA)
		}
		var found int
		if approximate {
			found = list.ascending(want)
		} else {
			found = list.find(want)
		}
		// A value that is not there is #N/A even when the index is wrong too.
		if found < 0 {
			return ErrorValue(ErrorNA)
		}
		size := b.cols
		if across {
			size = b.rows
		}
		n = math.Trunc(n)
		switch {
		case n < 1:
			return ErrorValue(ErrorValueError)
		case n > float64(size):
			return ErrorValue(ErrorRef)
		case across:
			return b.at(c, int(n)-1, found)
		}
		return b.at(c, found, int(n)-1)
	}
}

// lookup is LOOKUP(value, list, result). Without a result list the first
// argument is a table: searched along its longer side, answering from the
// last row or column.
func lookup(c *Call, args []Value) Value {
	want := args[0]
	b, code := c.block(args[1])
	if code != 0 {
		return ErrorValue(code)
	}
	across := b.cols > b.rows
	list := b.column(c, 0)
	if across {
		list = b.row(c, 0)
	}
	found := -1
	if want.kind != KindBlank {
		found = list.ascending(want)
	}
	if len(args) < 3 {
		switch {
		case found < 0:
			return ErrorValue(ErrorNA)
		case across:
			return b.at(c, b.rows-1, found)
		}
		return b.at(c, found, b.cols-1)
	}
	result := args[2]
	r, code := c.block(result)
	if code != 0 {
		return ErrorValue(code)
	}
	if r.rows > 1 && r.cols > 1 || found < 0 {
		return ErrorValue(ErrorNA)
	}
	row, col := found, 0
	if r.cols > 1 || r.rows == 1 && across {
		row, col = 0, found
	}
	if r.array == nil {
		// A short result range is read on past its end, as far as the sheet
		// goes.
		a := r.area
		a.Row1, a.Column1 = a.Row1+row, a.Column1+col
		if a.Row1 > MaxRows || a.Column1 > MaxColumns {
			return ErrorValue(ErrorNA)
		}
		a.Row2, a.Column2 = a.Row1, a.Column1
		return c.cell(a)
	}
	if row >= r.rows || col >= r.cols {
		return ErrorValue(ErrorNA)
	}
	return r.at(c, row, col)
}

// extended is the search XMATCH and XLOOKUP share. match is 0 for an equal
// value, -1 or 1 for the next smaller or larger one, 2 for wildcards and 3
// for a regular expression; search is 1 or -1 for first to last and back, 2
// or -2 for a binary search of an ascending or descending list.
func (c *Call) extended(want Value, list *lookList, args []Value, matchAt int) (int, ErrorCode) {
	mode, code := c.option(args, matchAt, 0, -1, 3)
	if code != 0 {
		return 0, code
	}
	search, code := c.option(args, matchAt+1, 1, -2, 2)
	if code != 0 {
		return 0, code
	}
	if search == 0 || mode >= 2 && (search == 2 || search == -2) {
		return 0, ErrorValueError
	}
	reverse := search == -1
	switch {
	case search == 2 || search == -2:
		return list.binary(want, mode, search == -2), 0
	case mode == 0:
		return list.exact(want, reverse), 0
	case mode == 2:
		if want.kind != KindText {
			return list.exact(want, reverse), 0
		}
		w := compileWildcard(want.str)
		return list.matching(func(s string) bool { return w.match(c, s) }, reverse), 0
	case mode == 3:
		if want.kind != KindText {
			return 0, ErrorValueError
		}
		matches, code := c.regexMatcher(want.str, false)
		if code != 0 {
			return 0, code
		}
		var failed ErrorCode // the pattern ran past the matching limit
		at := list.matching(func(s string) bool {
			if failed != 0 {
				return false
			}
			ok, code := matches(s)
			failed = code
			return ok && code == 0
		}, reverse)
		if failed != 0 {
			return 0, failed
		}
		return at, 0
	}
	return list.nearest(want, mode, reverse), 0
}

// xmatch is XMATCH(value, list, match_mode, search_mode).
func xmatch(c *Call, args []Value) Value {
	b, code := c.block(args[1])
	if code != 0 {
		return ErrorValue(code)
	}
	list, ok := b.list(c)
	if !ok {
		return ErrorValue(ErrorValueError)
	}
	found, code := c.extended(args[0], &list, args, 2)
	if code != 0 {
		return ErrorValue(code)
	}
	if found < 0 {
		return ErrorValue(ErrorNA)
	}
	return NumberValue(float64(found + 1))
}

// xlookup is XLOOKUP(value, list, results, if_not_found, match_mode,
// search_mode). A range of results gives a reference.
func xlookup(c *Call, args []Value) Value {
	b, code := c.block(args[1])
	if code != 0 {
		return ErrorValue(code)
	}
	r, code := c.block(args[2])
	if code != 0 {
		return ErrorValue(code)
	}
	list, ok := b.list(c)
	if !ok {
		return ErrorValue(ErrorValueError)
	}
	// The results run the same way as the list; a list of one value may be
	// either.
	down := b.cols == 1 && b.rows > 1 || b.rows == 1 && b.cols == 1 && r.rows == 1
	if down && r.rows != b.rows || !down && r.cols != b.cols {
		return ErrorValue(ErrorValueError)
	}
	found, code := c.extended(args[0], &list, args, 4)
	if code != 0 {
		return ErrorValue(code)
	}
	if found < 0 {
		if len(args) > 3 && !args[3].missing {
			return args[3]
		}
		return ErrorValue(ErrorNA)
	}
	if r.array == nil {
		a := r.area
		if down {
			a.Row1 += found
			a.Row2 = a.Row1
		} else {
			a.Column1 += found
			a.Column2 = a.Column1
		}
		return ReferenceValue(a)
	}
	rows, cols := 1, r.cols
	if !down {
		rows, cols = r.rows, 1
	}
	if rows*cols == 1 {
		if down {
			return r.at(c, found, 0)
		}
		return r.at(c, 0, found)
	}
	out := c.NewArray(rows, cols)
	for i := range out.data {
		if down {
			out.data[i] = r.at(c, found, i)
		} else {
			out.data[i] = r.at(c, i, found)
		}
	}
	return ArrayValue(out)
}
