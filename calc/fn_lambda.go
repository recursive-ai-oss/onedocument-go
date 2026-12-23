package calc

import (
	"math"
	"strings"
)

// LET, LAMBDA and the functions that take a lambda.

func init() {
	over := []ArgKind{ArgAny}
	register(
		Function{Name: "LET", MinArgs: 3, MaxArgs: 253, Lazy: let},
		Function{Name: "LAMBDA", MinArgs: 1, MaxArgs: 254, Lazy: lambda},
		Function{Name: "ISOMITTED", MinArgs: 1, MaxArgs: 1, Params: over, Eval: isOmitted},
		Function{Name: "MAP", MinArgs: 2, MaxArgs: 254, Params: over, Eval: mapFunc},
		Function{Name: "REDUCE", MinArgs: 2, MaxArgs: 3, Params: over, HandlesErrors: true, Eval: reduce},
		Function{Name: "SCAN", MinArgs: 2, MaxArgs: 3, Params: over, HandlesErrors: true, Eval: scanFunc},
		Function{Name: "BYROW", MinArgs: 2, MaxArgs: 2, Params: over, Eval: byLine(false)},
		Function{Name: "BYCOL", MinArgs: 2, MaxArgs: 2, Params: over, Eval: byLine(true)},
		Function{Name: "MAKEARRAY", MinArgs: 3, MaxArgs: 3, Params: []ArgKind{ArgScalar, ArgScalar, ArgAny}, Eval: makeArray},
	)
}

func let(c *Call, args []Node) Value {
	if len(args)%2 != 1 {
		return ErrorValue(ErrorValueError)
	}
	saved := c.env
	defer func() { c.env = saved }()
	for i := 0; i+1 < len(args); i += 2 {
		name, ok := args[i].(*NameNode)
		if !ok || !name.Sheet.IsZero() {
			return ErrorValue(ErrorValueError)
		}
		for j := 0; j < i; j += 2 {
			if strings.EqualFold(args[j].(*NameNode).Name, name.Name) {
				return ErrorValue(ErrorValueError)
			}
		}
		v := c.Eval(args[i+1])
		c.env = &scope{name: name.Name, value: v, parent: c.env}
	}
	return c.Eval(args[len(args)-1])
}

func lambda(c *Call, args []Node) Value {
	l := &Lambda{body: args[len(args)-1], shift: c.shift, env: c.env}
	for _, a := range args[:len(args)-1] {
		name, ok := a.(*NameNode)
		if !ok || !name.Sheet.IsZero() {
			return ErrorValue(ErrorValueError)
		}
		for _, p := range l.params {
			if strings.EqualFold(p, name.Name) {
				return ErrorValue(ErrorValueError)
			}
		}
		if name.Optional {
			l.optional++
		} else if l.optional > 0 {
			return ErrorValue(ErrorValueError)
		}
		l.params = append(l.params, name.Name)
	}
	return lambdaValue(l)
}

func isOmitted(_ *Call, args []Value) Value { return BoolValue(args[0].missing) }

// lambdaArgument returns the lambda passed to a helper that will call it
// with n values, or the error to give instead.
func lambdaArgument(v Value, n int) (*Lambda, Value) {
	if l := v.Lambda(); l != nil && l.takes(n) {
		return l, Value{}
	}
	return nil, ErrorValue(ErrorValueError)
}

func (l *Lambda) takes(n int) bool {
	if l.set != nil {
		return false
	}
	if l.builtin != nil {
		return l.builtin.accepts(n)
	}
	return n <= len(l.params) && n >= len(l.params)-l.optional
}

// single calls a lambda whose result fills one element of an array. ok is
// false when the result is a larger array or a lambda, which makes the whole
// array of results #CALC!.
func (c *Call) single(l *Lambda, args ...Value) (v Value, ok bool) {
	v = c.Value(c.Invoke(l, args...))
	switch {
	case v.kind == KindLambda:
		return v, false
	case v.kind == KindArray:
		a := v.Array()
		return a.data[0], len(a.data) == 1
	}
	return v, true
}

// source is an argument of MAP or REDUCE: an array, or a reference whose
// cells are handed to the lambda as references, so that functions such as ROW
// still see where they are.
type source struct {
	v          Value
	rows, cols int
}

func (c *Call) source(v Value) (source, ErrorCode) {
	if areas := v.Areas(); len(areas) == 1 && areas[0].Rows() < MaxRows && areas[0].Columns() < MaxColumns {
		return source{v: v, rows: areas[0].Rows(), cols: areas[0].Columns()}, 0
	}
	v = c.Value(v)
	switch v.kind {
	case KindArray:
		return source{v: v, rows: v.Array().rows, cols: v.Array().cols}, 0
	case KindError:
		return source{}, v.code
	}
	return source{v: v, rows: 1, cols: 1}, 0
}

// at returns the element at r, k. Unlike an operator, MAP does not repeat a
// single row or column: what one array lacks is #N/A.
func (s source) at(r, k int) Value {
	if r >= s.rows || k >= s.cols {
		return ErrorValue(ErrorNA)
	}
	switch s.v.kind {
	case KindArray:
		return s.v.Array().At(r, k)
	case KindReference:
		a := s.v.Areas()[0]
		a.Row1, a.Column1 = a.Row1+r, a.Column1+k
		a.Row2, a.Column2 = a.Row1, a.Column1
		return ReferenceValue(a)
	}
	return s.v
}

func mapFunc(c *Call, args []Value) Value {
	l, bad := lambdaArgument(args[len(args)-1], len(args)-1)
	if l == nil {
		return bad
	}
	var sources []source
	rows, cols := 0, 0
	for _, a := range args[:len(args)-1] {
		s, code := c.source(a)
		if code != 0 {
			return ErrorValue(code)
		}
		sources = append(sources, s)
		rows, cols = max(rows, s.rows), max(cols, s.cols)
	}
	out := c.NewArray(rows, cols)
	values := make([]Value, len(sources))
	for r := range rows {
		for k := range cols {
			for i, s := range sources {
				values[i] = s.at(r, k)
			}
			v, ok := c.single(l, values...)
			if !ok {
				return ErrorValue(ErrorCalc)
			}
			out.data[r*cols+k] = v
		}
	}
	return ArrayValue(out)
}

// accumulation reads the arguments of REDUCE and SCAN: the lambda, the array
// and the initial value. Without one, the first element starts the
// accumulation and is not passed to the lambda; skip is then 1.
func (c *Call) accumulation(args []Value) (l *Lambda, s source, acc Value, skip int, failed Value) {
	if l, failed = lambdaArgument(args[len(args)-1], 2); l == nil {
		return
	}
	array := args[0]
	if len(args) == 3 {
		acc, array = args[0], args[1]
	}
	s, code := c.source(array)
	if code != 0 {
		return nil, s, acc, 0, ErrorValue(code)
	}
	if len(args) < 3 || acc.missing {
		acc, skip = s.at(0, 0), 1
	}
	return l, s, acc, skip, Value{}
}

func reduce(c *Call, args []Value) Value {
	l, s, acc, skip, failed := c.accumulation(args)
	if l == nil {
		return failed
	}
	for i := skip; i < s.rows*s.cols; i++ {
		acc = c.Invoke(l, acc, s.at(i/s.cols, i%s.cols))
	}
	return acc
}

func scanFunc(c *Call, args []Value) Value {
	l, s, acc, skip, failed := c.accumulation(args)
	if l == nil {
		return failed
	}
	out := c.NewArray(s.rows, s.cols)
	if skip == 1 {
		out.data[0] = c.element(acc)
	}
	for i := skip; i < len(out.data); i++ {
		v, ok := c.single(l, acc, s.at(i/s.cols, i%s.cols))
		if !ok {
			return ErrorValue(ErrorCalc)
		}
		acc, out.data[i] = v, v
	}
	return ArrayValue(out)
}

// byLine calls a lambda once for each row, or column, of an array. A
// reference is handed over as a reference to the row or column.
func byLine(columns bool) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		l, bad := lambdaArgument(args[1], 1)
		if l == nil {
			return bad
		}
		s, code := c.source(args[0])
		if code != 0 {
			return ErrorValue(code)
		}
		b := arrayBlock(s)
		if s.v.kind != KindReference {
			b.v = ArrayValue(asArray(s.v))
		}
		n := s.rows
		if columns {
			n = s.cols
		}
		var out *Array
		if columns {
			out = c.NewArray(1, n)
		} else {
			out = c.NewArray(n, 1)
		}
		for i := range n {
			var line Value
			if columns {
				line = c.part(b, 0, s.rows, i, i+1)
			} else {
				line = c.part(b, i, i+1, 0, s.cols)
			}
			v, ok := c.single(l, line)
			if !ok {
				return ErrorValue(ErrorCalc)
			}
			out.data[i] = v
		}
		return ArrayValue(out)
	}
}

func makeArray(c *Call, args []Value) Value {
	l, bad := lambdaArgument(args[2], 2)
	if l == nil {
		return bad
	}
	rows, code := c.Number(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	cols, code := c.Number(args[1])
	if code != 0 {
		return ErrorValue(code)
	}
	// The sizes are not truncated: a fraction is refused.
	if rows != math.Trunc(rows) || cols != math.Trunc(cols) || rows < 1 || cols < 1 || rows > MaxRows || cols > MaxColumns {
		return ErrorValue(ErrorValueError)
	}
	out := c.NewArray(int(rows), int(cols))
	for r := range out.rows {
		for k := range out.cols {
			v, ok := c.single(l, NumberValue(float64(r+1)), NumberValue(float64(k+1)))
			if !ok {
				return ErrorValue(ErrorCalc)
			}
			out.data[r*out.cols+k] = v
		}
	}
	return ArrayValue(out)
}
