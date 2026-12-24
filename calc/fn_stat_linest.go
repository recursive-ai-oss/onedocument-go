package calc

import (
	"math"

	"recursiveai.org/go/onedocument/internal/special"
)

// LINEST, LOGEST, TREND and GROWTH: least squares with any number of
// variables.

// design is the known values of a regression: n observations of k variables.
type design struct {
	y []float64
	x [][]float64 // one slice of n per variable
	// How the variables lie in the argument, which the new values of TREND
	// follow: by columns, by rows, or one variable of any shape.
	byColumn, byRow bool
	rows, cols      int // of the known y
}

func (c *Call) numbersOf(v Value) (*Array, []float64, ErrorCode) {
	a := asArray(v)
	out := make([]float64, len(a.data))
	for i, x := range a.data {
		switch x.kind {
		case KindNumber:
			out[i] = x.num
		case KindError:
			return nil, nil, x.code
		default:
			return nil, nil, ErrorValueError
		}
	}
	c.Step(len(out))
	return a, out, 0
}

// shapeOf reads the known y and x and how the variables lie in them.
func (c *Call) shapeOf(args []Value) (design, ErrorCode) {
	ya, y, code := c.numbersOf(args[0])
	if code != 0 {
		return design{}, code
	}
	d := design{y: y, rows: ya.rows, cols: ya.cols}
	n := len(y)
	if len(args) < 2 || args[1].missing {
		x := make([]float64, n)
		for i := range x {
			x[i] = float64(i + 1)
		}
		d.x = [][]float64{x}
		return d, 0
	}
	xa, x, code := c.numbersOf(args[1])
	if code != 0 {
		return design{}, code
	}
	switch {
	case xa.rows == ya.rows && xa.cols == ya.cols:
		d.x = [][]float64{x}
	case ya.cols == 1 && xa.rows == ya.rows:
		d.byColumn = true
		for k := range xa.cols {
			col := make([]float64, n)
			for i := range col {
				col[i] = x[i*xa.cols+k]
			}
			d.x = append(d.x, col)
		}
	case ya.rows == 1 && xa.cols == ya.cols:
		d.byRow = true
		for k := range xa.rows {
			d.x = append(d.x, x[k*xa.cols:(k+1)*xa.cols])
		}
	default:
		return design{}, ErrorRef
	}
	return d, 0
}

// designOf reads the known y and x. logs takes the logarithm of y.
func (c *Call) designOf(args []Value, logs bool) (design, ErrorCode) {
	d, code := c.shapeOf(args)
	if code != 0 || !logs {
		return d, code
	}
	for i, v := range d.y {
		if v <= 0 {
			return design{}, ErrorNum
		}
		d.y[i] = math.Log(v)
	}
	return d, 0
}

// fit is a least squares solution, worked in double-double so that what is
// derived from it is good to the last bit.
type fit struct {
	b    special.DD
	m    []special.DD // by variable
	used int          // variables that are no combination of others
	// inverse of the triangle R with X = QR, for the standard errors; a
	// column of a dropped variable is zero.
	inverse [][]special.DD
	means   []special.DD
	// sums of squares of the regression and of what is left
	explained, residual special.DD
}

func dot(a, b []special.DD) special.DD {
	var s special.DD
	for i := range a {
		s = s.Add(a[i].Mul(b[i]))
	}
	return s
}

// less takes p times q from v.
func less(v []special.DD, p special.DD, q []special.DD) {
	for t := range v {
		v[t] = v[t].Sub(p.Mul(q[t]))
	}
}

// solve fits d by the modified Gram-Schmidt process. With a constant term the
// variables are centred first. A variable that depends on those before it gets
// the coefficient 0.
func (c *Call) solveFit(d design, constant bool) fit {
	n, k := len(d.y), len(d.x)
	c.cube(n, k, 2*k)
	f := fit{m: make([]special.DD, k), means: make([]special.DD, k)}
	var meanY special.DD
	if constant {
		meanY, _ = special.Moments(d.y)
	}
	q := make([][]special.DD, k)
	r := make([][]special.DD, k)
	used := make([]bool, k)
	for j := range k {
		v := make([]special.DD, n)
		if constant {
			f.means[j], _ = special.Moments(d.x[j])
		}
		for i, x := range d.x[j] {
			v[i] = special.D(x).Sub(f.means[j])
		}
		size := math.Sqrt(dot(v, v).Hi)
		r[j] = make([]special.DD, k)
		for range 2 { // a second pass restores orthogonality
			for i := range j {
				if used[i] {
					p := dot(q[i], v)
					r[i][j] = r[i][j].Add(p)
					less(v, p, q[i])
				}
			}
		}
		norm := dot(v, v).Sqrt()
		if norm.Hi <= size*1e-10 || norm.Hi == 0 {
			continue
		}
		used[j] = true
		f.used++
		r[j][j] = norm
		for t := range v {
			v[t] = v[t].Div(norm)
		}
		q[j] = v
	}
	rest := make([]special.DD, n)
	for i, y := range d.y {
		rest[i] = special.D(y).Sub(meanY)
	}
	total := dot(rest, rest)
	z := make([]special.DD, k)
	for j := range k {
		if used[j] {
			z[j] = dot(q[j], rest)
			less(rest, z[j], q[j])
		}
	}
	f.residual = dot(rest, rest)
	if f.residual.Hi <= total.Hi*1e-30 {
		f.residual = special.D(0)
	}
	f.explained = total.Sub(f.residual)
	f.inverse = make([][]special.DD, k)
	for i := range k {
		f.inverse[i] = make([]special.DD, k)
	}
	for j := range k {
		if !used[j] {
			continue
		}
		f.inverse[j][j] = special.D(1).Div(r[j][j])
		for i := j - 1; i >= 0; i-- {
			if !used[i] {
				continue
			}
			var s special.DD
			for t := i + 1; t <= j; t++ {
				s = s.Add(r[i][t].Mul(f.inverse[t][j]))
			}
			f.inverse[i][j] = s.Neg().Div(r[i][i])
		}
	}
	for i := range k {
		f.m[i] = dot(f.inverse[i], z)
	}
	if constant {
		f.b = meanY.Sub(dot(f.m, f.means))
	}
	return f
}

// flag reads an optional logical argument that is TRUE when left out.
func (c *Call) flag(args []Value, i int, fallback bool) (bool, ErrorCode) {
	if i >= len(args) || args[i].missing {
		return fallback, 0
	}
	v := c.Value(args[i])
	if a := v.Array(); a != nil {
		v = a.data[0]
	}
	return ToBool(v)
}

func estimate(logs bool) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		constant, code := c.flag(args, 2, true)
		if code != 0 {
			return ErrorValue(code)
		}
		statistics, code := c.flag(args, 3, false)
		if code != 0 {
			return ErrorValue(code)
		}
		d, code := c.designOf(args, logs)
		if code != 0 {
			return ErrorValue(code)
		}
		f := c.solveFit(d, constant)
		k := len(d.x)
		rows := 1
		if statistics {
			rows = 5
		}
		out := c.NewArray(rows, k+1)
		for i := range out.data {
			out.data[i] = ErrorValue(ErrorNA)
		}
		back := func(x float64) Value {
			if logs {
				x = math.Exp(x)
			}
			return NumberValue(x)
		}
		// The coefficients stand in the reverse order of the variables.
		for j := range k {
			out.data[j] = back(f.m[k-1-j].Hi)
		}
		out.data[k] = back(f.b.Hi)
		if !statistics {
			return ArrayValue(out)
		}
		df := len(d.y) - f.used
		if constant {
			df--
		}
		var variance special.DD
		if df > 0 {
			variance = f.residual.Over(float64(df))
		}
		width := k + 1
		for j := range k {
			row := f.inverse[k-1-j]
			out.data[width+j] = NumberValue(variance.Mul(dot(row, row)).Sqrt().Hi)
		}
		if constant {
			// se² of b = s² (1/n + m' (X'X)⁻¹ m) over the means m.
			sum := special.D(1).Over(float64(len(d.y)))
			for j := range k {
				var p special.DD
				for i := range k {
					p = p.Add(f.means[i].Mul(f.inverse[i][j]))
				}
				sum = sum.Add(p.Mul(p))
			}
			out.data[width+k] = NumberValue(variance.Mul(sum).Sqrt().Hi)
		}
		total := f.explained.Add(f.residual)
		r2 := 1.0
		if total.Hi != 0 {
			r2 = f.explained.Div(total).Hi
		}
		out.data[2*width] = NumberValue(r2)
		out.data[2*width+1] = NumberValue(variance.Sqrt().Hi)
		if f.used > 0 && variance.Hi > 0 {
			out.data[3*width] = NumberValue(f.explained.Over(float64(f.used)).Div(variance).Hi)
		} else {
			out.data[3*width] = numError
		}
		out.data[3*width+1] = NumberValue(float64(df))
		out.data[4*width] = NumberValue(f.explained.Hi)
		out.data[4*width+1] = NumberValue(f.residual.Hi)
		return ArrayValue(out)
	}
}

// trend predicts y for new values of the variables.
func trend(logs bool) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		constant, code := c.flag(args, 3, true)
		if code != 0 {
			return ErrorValue(code)
		}
		d, code := c.designOf(args, logs)
		if code != 0 {
			return ErrorValue(code)
		}
		var (
			at         [][]float64 // the variables of each prediction
			rows, cols int
		)
		if len(args) < 3 || args[2].missing {
			rows, cols = d.rows, d.cols
			at = make([][]float64, len(d.y))
			for i := range at {
				for _, x := range d.x {
					at[i] = append(at[i], x[i])
				}
			}
		} else {
			a, x, code := c.numbersOf(args[2])
			if code != 0 {
				return ErrorValue(code)
			}
			k := len(d.x)
			switch {
			case d.byColumn:
				if a.cols != k {
					return ErrorValue(ErrorRef)
				}
				rows, cols = a.rows, 1
				for i := range a.rows {
					at = append(at, x[i*k:(i+1)*k])
				}
			case d.byRow:
				if a.rows != k {
					return ErrorValue(ErrorRef)
				}
				rows, cols = 1, a.cols
				for i := range a.cols {
					row := make([]float64, k)
					for j := range k {
						row[j] = x[j*a.cols+i]
					}
					at = append(at, row)
				}
			default:
				rows, cols = a.rows, a.cols
				for i := range x {
					at = append(at, x[i:i+1])
				}
			}
		}
		f := c.solveFit(d, constant)
		out := c.NewArray(rows, cols)
		for i, x := range at {
			sum := f.b
			for j, v := range x {
				sum = sum.Add(f.m[j].Times(v))
			}
			y := sum.Hi
			if logs {
				y = math.Exp(y)
			}
			out.data[i] = NumberValue(y)
		}
		return ArrayValue(out)
	}
}

func init() {
	arrays := []ArgKind{ArgArray, ArgArray, ArgAny, ArgAny}
	register(
		Function{Name: "LINEST", MinArgs: 1, MaxArgs: 4, Params: arrays, Eval: estimate(false)},
		Function{Name: "LOGEST", MinArgs: 1, MaxArgs: 4, Params: arrays, Eval: estimate(true)},
		Function{Name: "TREND", MinArgs: 1, MaxArgs: 4, Params: []ArgKind{ArgArray, ArgArray, ArgArray, ArgAny}, Eval: trend(false)},
		Function{Name: "GROWTH", MinArgs: 1, MaxArgs: 4, Params: []ArgKind{ArgArray, ArgArray, ArgArray, ArgAny}, Eval: trend(true)},
	)
}
