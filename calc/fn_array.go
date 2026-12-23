package calc

import "math"

// Dynamic array functions.

func init() {
	register(
		Function{Name: "SEQUENCE", MinArgs: 1, MaxArgs: 4, Eval: sequence},
		Function{Name: "FILTER", MinArgs: 2, MaxArgs: 3, Params: []ArgKind{ArgArray, ArgArray, ArgAny}, Eval: filter},
	)
}

func sequence(c *Call, args []Value) Value {
	var n [4]float64
	for i, fallback := range [...]float64{1, 1, 1, 1} {
		v := fallback
		if i < len(args) && !args[i].missing {
			f, code := c.Number(args[i])
			if code != 0 {
				return ErrorValue(code)
			}
			v = f
		}
		n[i] = v
	}
	rows, cols := math.Trunc(n[0]), math.Trunc(n[1])
	switch {
	case rows < 0 || cols < 0:
		return ErrorValue(ErrorValueError)
	case rows == 0 || cols == 0:
		return ErrorValue(ErrorCalc)
	// Excel makes an array wider than a sheet, up to as wide as one is high;
	// it then cannot spill.
	case rows > MaxRows || cols > MaxRows:
		return ErrorValue(ErrorValueError)
	}
	out := c.NewArray(int(rows), int(cols))
	for i := range out.data {
		out.data[i] = NumberValue(n[2] + float64(float64(i)*n[3]))
	}
	return ArrayValue(out)
}

// filter keeps the rows, or the columns, of an array for which the matching
// element of include is true.
func filter(c *Call, args []Value) Value {
	src, include := asArray(args[0]), asArray(args[1])
	var byRow bool
	switch {
	case include.cols == 1 && include.rows == src.rows:
		byRow = true
	case include.rows == 1 && include.cols == src.cols:
	default:
		return ErrorValue(ErrorValueError)
	}
	var keep []int
	for i, v := range include.data {
		c.Step(1)
		b, code := ToBool(v)
		if code != 0 {
			return ErrorValue(code)
		}
		if b {
			keep = append(keep, i)
		}
	}
	if len(keep) == 0 {
		if len(args) > 2 && !args[2].missing {
			return args[2]
		}
		return ErrorValue(ErrorCalc)
	}
	rows, cols := src.rows, src.cols
	if byRow {
		rows = len(keep)
	} else {
		cols = len(keep)
	}
	out := c.NewArray(rows, cols)
	for r := range rows {
		for k := range cols {
			i, j := r, k
			if byRow {
				i = keep[r]
			} else {
				j = keep[k]
			}
			out.data[r*cols+k] = src.data[i*src.cols+j]
		}
	}
	return ArrayValue(out)
}

// asArray views a scalar as a one-element array.
func asArray(v Value) *Array {
	if a := v.Array(); a != nil {
		return a
	}
	return &Array{rows: 1, cols: 1, data: []Value{v}}
}
