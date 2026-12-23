package calc

// Functions that cut, join and reshape arrays.

func init() {
	cut := []ArgKind{ArgAny, ArgScalar, ArgScalar}
	choose := []ArgKind{ArgArray}
	flat := []ArgKind{ArgArray, ArgScalar, ArgScalar}
	register(
		Function{Name: "TAKE", MinArgs: 2, MaxArgs: 3, Params: cut, Eval: takeOrDrop(false)},
		Function{Name: "DROP", MinArgs: 2, MaxArgs: 3, Params: cut, Eval: takeOrDrop(true)},
		Function{Name: "CHOOSEROWS", MinArgs: 2, MaxArgs: 254, Params: choose, Eval: chooseLines(false)},
		Function{Name: "CHOOSECOLS", MinArgs: 2, MaxArgs: 254, Params: choose, Eval: chooseLines(true)},
		Function{Name: "EXPAND", MinArgs: 2, MaxArgs: 4, HandlesErrors: true,
			Params: []ArgKind{ArgArray, ArgScalar, ArgScalar, ArgArray}, Eval: expand},
		Function{Name: "HSTACK", MinArgs: 1, MaxArgs: 254, Params: []ArgKind{ArgAny}, Eval: stack(true)},
		Function{Name: "VSTACK", MinArgs: 1, MaxArgs: 254, Params: []ArgKind{ArgAny}, Eval: stack(false)},
		Function{Name: "TOROW", MinArgs: 1, MaxArgs: 3, Params: flat, Eval: flatten(false)},
		Function{Name: "TOCOL", MinArgs: 1, MaxArgs: 3, Params: flat, Eval: flatten(true)},
		Function{Name: "WRAPROWS", MinArgs: 2, MaxArgs: 3, Params: flat, HandlesErrors: true, Eval: wrapLines(false)},
		Function{Name: "WRAPCOLS", MinArgs: 2, MaxArgs: 3, Params: flat, HandlesErrors: true, Eval: wrapLines(true)},
		Function{Name: "TRIMRANGE", MinArgs: 1, MaxArgs: 3, Params: cut, Eval: trimRange},
	)
}

// block is a reference to one area or an array, for functions that answer
// with a part of what they are given and keep a reference a reference.
type arrayBlock struct {
	v          Value
	rows, cols int
}

func blockOf(v Value) (arrayBlock, ErrorCode) {
	switch v.kind {
	case KindReference:
		areas := v.Areas()
		if len(areas) != 1 {
			return arrayBlock{}, ErrorValueError
		}
		return arrayBlock{v, areas[0].Rows(), areas[0].Columns()}, 0
	case KindError:
		return arrayBlock{}, v.code
	case KindLambda:
		return arrayBlock{}, ErrorValueError
	}
	a := asArray(v)
	return arrayBlock{ArrayValue(a), a.rows, a.cols}, 0
}

// part returns the rows top to bottom and columns left to right, all from 0 and the end
// excluded.
func (c *Call) part(b arrayBlock, top, bottom, left, right int) Value {
	if b.v.kind == KindReference {
		a := b.v.Areas()[0]
		a.Row1, a.Row2 = a.Row1+top, a.Row1+bottom-1
		a.Column1, a.Column2 = a.Column1+left, a.Column1+right-1
		return ReferenceValue(a)
	}
	src := b.v.Array()
	out := c.NewArray(bottom-top, right-left)
	for r := range out.rows {
		copy(out.data[r*out.cols:(r+1)*out.cols], src.data[(top+r)*src.cols+left:])
	}
	return ArrayValue(out)
}

// takeOrDrop keeps or removes rows and columns at the start of an array, or
// at its end for negative counts.
func takeOrDrop(drop bool) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		b, code := blockOf(args[0])
		if code != 0 {
			return ErrorValue(code)
		}
		bounds := [2][2]int{{0, b.rows}, {0, b.cols}}
		for i := range bounds {
			if i+1 >= len(args) || args[i+1].missing {
				continue
			}
			n, code := c.wholeArgument(args[i+1])
			if code != 0 {
				return ErrorValue(code)
			}
			size := bounds[i][1]
			count := min(max(n, -n), size)
			switch {
			case drop && n >= 0:
				bounds[i] = [2]int{count, size}
			case drop:
				bounds[i] = [2]int{0, size - count}
			case n >= 0:
				bounds[i] = [2]int{0, count}
			default:
				bounds[i] = [2]int{size - count, size}
			}
		}
		if bounds[0][0] == bounds[0][1] || bounds[1][0] == bounds[1][1] {
			return ErrorValue(ErrorCalc)
		}
		return c.part(b, bounds[0][0], bounds[0][1], bounds[1][0], bounds[1][1])
	}
}

// chooseLines picks rows, or columns, by number; negative numbers count from
// the end.
func chooseLines(cols bool) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		x := sortAxis{asArray(args[0]), cols}
		var order []int
		for i := 1; i < len(args); i++ {
			list, code := c.wholeList(args, i, 0)
			if code != 0 {
				return ErrorValue(code)
			}
			for _, n := range list {
				if n < 0 {
					n += x.length() + 1
				}
				if n < 1 || n > x.length() {
					return ErrorValue(ErrorValueError)
				}
				order = append(order, n-1)
			}
		}
		return c.pick(x, order)
	}
}

// padValue is the optional value that fills the cells an array lacks.
func padValue(args []Value, i int) (Value, ErrorCode) {
	if i >= len(args) || args[i].missing {
		return ErrorValue(ErrorNA), 0
	}
	a := asArray(args[i])
	if len(a.data) != 1 {
		return Value{}, ErrorValueError
	}
	return a.data[0], 0
}

func expand(c *Call, args []Value) Value {
	for _, v := range args[:min(len(args), 3)] {
		if v.kind == KindError {
			return v
		}
	}
	src := asArray(args[0])
	size := [2]int{src.rows, src.cols}
	for i := range size {
		if i+1 >= len(args) || args[i+1].missing {
			continue
		}
		n, code := c.wholeArgument(args[i+1])
		if code != 0 {
			return ErrorValue(code)
		}
		if n < size[i] || n > [2]int{MaxRows, MaxColumns}[i] {
			return ErrorValue(ErrorValueError)
		}
		size[i] = n
	}
	pad, code := padValue(args, 3)
	if code != 0 {
		return ErrorValue(code)
	}
	out := c.NewArray(size[0], size[1])
	for r := range out.rows {
		for k := range out.cols {
			v := pad
			if r < src.rows && k < src.cols {
				v = src.data[r*src.cols+k]
			}
			out.data[r*out.cols+k] = v
		}
	}
	return ArrayValue(out)
}

// stack joins arrays side by side or one above the other. Joining functions
// instead makes the list of functions that GROUPBY and PIVOTBY take.
func stack(across bool) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		var parts []*Array
		var functions []*Lambda
		rows, cols := 0, 0
		for _, v := range args {
			if l := v.Lambda(); l != nil {
				if l.set != nil {
					functions = append(functions, l.set...)
				} else {
					functions = append(functions, l)
				}
				c.step(len(functions))
				continue
			}
			v = c.Value(v)
			if v.kind == KindError {
				return v
			}
			a := asArray(v)
			parts = append(parts, a)
			if across {
				rows, cols = max(rows, a.rows), min(cols+a.cols, MaxColumns+1)
			} else {
				rows, cols = min(rows+a.rows, MaxRows+1), max(cols, a.cols)
			}
		}
		if functions != nil {
			if parts != nil || len(functions) > maxFunctionList {
				return ErrorValue(ErrorValueError)
			}
			return lambdaValue(&Lambda{set: functions, across: across})
		}
		if rows > MaxRows || cols > MaxColumns {
			return ErrorValue(ErrorValueError)
		}
		out := c.NewArray(rows, cols)
		for i := range out.data {
			out.data[i] = ErrorValue(ErrorNA)
		}
		top, left := 0, 0
		for _, a := range parts {
			for r := range a.rows {
				copy(out.data[(top+r)*cols+left:], a.data[r*a.cols:(r+1)*a.cols])
			}
			if across {
				left += a.cols
			} else {
				top += a.rows
			}
		}
		return ArrayValue(out)
	}
}

// maxFunctionList bounds a list of functions.
const maxFunctionList = 64

// flatten lists the elements of an array in one row or column, scanning by
// rows unless asked for columns, and leaving out blanks, errors or both.
func flatten(column bool) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		ignore := 0
		if len(args) > 1 && !args[1].missing {
			n, code := c.wholeArgument(args[1])
			if code != 0 {
				return ErrorValue(code)
			}
			ignore = n
		}
		byColumn, code := flagArgument(args, 2)
		if code != 0 {
			return ErrorValue(code)
		}
		if ignore < 0 || ignore > 3 {
			return ErrorValue(ErrorValueError)
		}
		src := asArray(args[0])
		x := sortAxis{src, byColumn}
		c.step(len(src.data))
		var kept []Value
		for i := range x.length() {
			for k := range x.width() {
				v := x.at(i, k)
				if ignore&1 != 0 && v.kind == KindBlank || ignore&2 != 0 && v.kind == KindError {
					continue
				}
				kept = append(kept, v)
			}
		}
		if len(kept) == 0 {
			return ErrorValue(ErrorCalc)
		}
		rows, cols := 1, len(kept)
		if column {
			rows, cols = cols, rows
		}
		if rows > MaxRows || cols > MaxColumns {
			return ErrorValue(ErrorNum)
		}
		out := c.NewArray(rows, cols)
		copy(out.data, kept)
		return ArrayValue(out)
	}
}

// wrap folds a row or column into rows, or columns, of a given length.
func wrapLines(columns bool) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		for _, v := range args[:2] {
			if v.kind == KindError {
				return v
			}
		}
		src := asArray(args[0])
		if src.rows != 1 && src.cols != 1 {
			return ErrorValue(ErrorValueError)
		}
		n, code := c.wholeArgument(args[1])
		if code != 0 {
			return ErrorValue(code)
		}
		if n < 1 {
			return ErrorValue(ErrorNum)
		}
		pad, code := padValue(args, 2)
		if code != 0 {
			return ErrorValue(code)
		}
		n = min(n, len(src.data))
		lines := (len(src.data) + n - 1) / n
		rows, cols := lines, n
		if columns {
			rows, cols = n, lines
		}
		if rows > MaxRows || cols > MaxColumns {
			return ErrorValue(ErrorNum)
		}
		out := c.NewArray(rows, cols)
		for i := range len(out.data) {
			v := pad
			if i < len(src.data) {
				v = src.data[i]
			}
			if columns {
				out.data[(i%n)*cols+i/n] = v
			} else {
				out.data[i] = v
			}
		}
		return ArrayValue(out)
	}
}

// trimRange removes the blank rows and columns at the edges of a range. The
// modes are 0 to keep them, 1 to remove leading ones, 2 trailing ones and 3,
// the default, both. An array is returned as it is.
func trimRange(c *Call, args []Value) Value {
	modes := [2]int{3, 3}
	for i := range modes {
		if i+1 >= len(args) || args[i+1].missing {
			continue
		}
		n, code := c.wholeArgument(args[i+1])
		if code != 0 {
			return ErrorValue(code)
		}
		if n < 0 || n > 3 {
			return ErrorValue(ErrorValueError)
		}
		modes[i] = n
	}
	if args[0].kind != KindReference {
		return args[0]
	}
	areas := args[0].Areas()
	if len(areas) != 1 {
		return ErrorValue(ErrorValueError)
	}
	a := areas[0]
	r1, c1, r2, c2 := a.Row2+1, a.Column2+1, a.Row1-1, a.Column1-1
	c.scan(a, func(row, col int, _ Value) bool {
		r1, c1, r2, c2 = min(r1, row), min(c1, col), max(r2, row), max(c2, col)
		return true
	})
	if r2 < a.Row1 {
		return ErrorValue(ErrorRef)
	}
	if modes[0]&1 != 0 {
		a.Row1 = r1
	}
	if modes[0]&2 != 0 {
		a.Row2 = r2
	}
	if modes[1]&1 != 0 {
		a.Column1 = c1
	}
	if modes[1]&2 != 0 {
		a.Column2 = c2
	}
	return ReferenceValue(a)
}
