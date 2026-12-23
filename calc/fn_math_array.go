package calc

import "math"

// Sums of products, series, matrices and random numbers.

func product(c *Call, args []Value) Value {
	r, found := 1.0, false
	if code := c.Numbers(args, func(f float64) { r = float64(r * f); found = true }); code != 0 {
		return ErrorValue(code)
	}
	if !found {
		return NumberValue(0)
	}
	return NumberValue(r)
}

func sumSquares(c *Call, args []Value) Value {
	total := 0.0
	if code := c.Numbers(args, func(f float64) { total += float64(f * f) }); code != 0 {
		return ErrorValue(code)
	}
	return NumberValue(total)
}

// sumProduct multiplies arrays of one shape element by element. Anything that
// is not a number counts as 0.
func sumProduct(c *Call, args []Value) Value {
	arrays := make([]*Array, len(args))
	for i, a := range args {
		arrays[i] = asArray(a)
		if arrays[i].rows != arrays[0].rows || arrays[i].cols != arrays[0].cols {
			return ErrorValue(ErrorValueError)
		}
	}
	total := 0.0
	for k := range arrays[0].data {
		term := 1.0
		for _, a := range arrays {
			switch v := a.data[k]; v.kind {
			case KindNumber:
				term = float64(term * v.num)
			case KindError:
				return v
			default:
				term = 0
			}
		}
		c.Step(1)
		total += term
	}
	return NumberValue(total)
}

// pairwise sums term over the positions where both arrays hold a number.
func pairwise(name string, term func(x, y float64) float64) Function {
	return Function{Name: name, MinArgs: 2, MaxArgs: 2, Params: []ArgKind{ArgArray, ArgArray}, Eval: func(c *Call, args []Value) Value {
		total := 0.0
		_, code := c.pairs(args[0], args[1], func(x, y float64) { total += term(x, y) })
		if code != 0 {
			return ErrorValue(code)
		}
		return NumberValue(total)
	}}
}

// pairs visits the positions of two equally large sets of values where both
// are numbers, and returns how many there were. Sets of different sizes are
// #N/A, and none at all #DIV/0!.
func (c *Call) pairs(a, b Value, visit func(x, y float64)) (int, ErrorCode) {
	p, q := asArray(a), asArray(b)
	if len(p.data) != len(q.data) {
		return 0, ErrorNA
	}
	n := 0
	for i, x := range p.data {
		y := q.data[i]
		if x.kind == KindError {
			return 0, x.code
		}
		if y.kind == KindError {
			return 0, y.code
		}
		if x.kind == KindNumber && y.kind == KindNumber {
			visit(x.num, y.num)
			n++
		}
	}
	c.Step(len(p.data))
	if n == 0 {
		return 0, ErrorDiv0
	}
	return n, 0
}

// seriesSum is the sum of coefficient i times x to the power n + i*m.
func seriesSum(c *Call, args []Value) Value {
	var head [3]float64
	for i := range head {
		if args[i].kind == KindBool {
			return ErrorValue(ErrorValueError)
		}
		f, code := c.Number(args[i])
		if code != 0 {
			return ErrorValue(code)
		}
		head[i] = f
	}
	total, i := 0.0, 0.0
	var failed Value
	c.Each(args[3], func(v Value) bool {
		switch v.kind {
		case KindNumber:
			x, power := head[0], head[1]+float64(i*head[2])
			switch p := raise(x, power); {
			case x == 0 && power < 0:
				failed = numError
				return false
			case x < 0 && power != math.Trunc(power):
				// Excel takes such a term as 0.
			case p.kind == KindError:
				failed = p
				return false
			default:
				total += float64(v.num * p.num)
			}
		case KindError:
			failed = v
			return false
		default:
			failed = ErrorValue(ErrorValueError)
			return false
		}
		i++
		return true
	})
	if failed.kind == KindError {
		return failed
	}
	return NumberValue(total)
}

// matrix reads an array of numbers into rows.
func (c *Call) matrix(v Value) ([][]float64, ErrorCode) {
	a := asArray(v)
	m := make([][]float64, a.rows)
	for r := range m {
		m[r] = make([]float64, a.cols)
		for k := range m[r] {
			x := a.data[r*a.cols+k]
			switch x.kind {
			case KindNumber:
				m[r][k] = x.num
			case KindError:
				return nil, x.code
			default:
				return nil, ErrorValueError
			}
		}
	}
	c.Step(len(a.data))
	return m, 0
}

// cube charges an elimination or a product of matrices.
func (c *Call) cube(n, m, k int) {
	if k > 0 && n > c.e.maxSteps/k/max(m, 1) {
		c.Step(c.e.maxSteps + 1)
	}
	c.Step(n * m * k)
}

func (c *Call) numbersArray(m [][]float64) Value {
	out := c.NewArray(len(m), len(m[0]))
	for r, row := range m {
		for k, x := range row {
			out.data[r*out.cols+k] = NumberValue(x)
		}
	}
	return ArrayValue(out)
}

func mmult(c *Call, args []Value) Value {
	a, code := c.matrix(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	b, code := c.matrix(args[1])
	if code != 0 {
		return ErrorValue(code)
	}
	if len(a[0]) != len(b) {
		return ErrorValue(ErrorValueError)
	}
	c.cube(len(a), len(b), len(b[0]))
	out := c.NewArray(len(a), len(b[0]))
	for r := range a {
		for k := range b[0] {
			s := 0.0
			for i := range b {
				s += float64(a[r][i] * b[i][k])
			}
			out.data[r*out.cols+k] = NumberValue(s)
		}
	}
	return ArrayValue(out)
}

// eliminate reduces a square matrix, widened by the columns of the identity
// when the inverse is wanted, with partial pivoting. It returns the
// determinant and whether the matrix is singular to working precision.
func (c *Call) eliminate(m [][]float64, invert bool) (det float64, singular bool) {
	n := len(m)
	scale := 0.0
	for _, row := range m {
		for _, x := range row[:n] {
			scale = max(scale, math.Abs(x))
		}
	}
	c.cube(n, n, len(m[0]))
	det = 1
	for col := range n {
		p := col
		for r := col + 1; r < n; r++ {
			if math.Abs(m[r][col]) > math.Abs(m[p][col]) {
				p = r
			}
		}
		if p != col {
			m[p], m[col] = m[col], m[p]
			det = -det
		}
		pivot := m[col][col]
		det = float64(det * pivot)
		if pivot == 0 {
			return 0, true
		}
		singular = singular || math.Abs(pivot) <= scale*float64(n)*0x1p-52
		for r := range n {
			if r == col || (!invert && r < col) {
				continue
			}
			f := m[r][col] / pivot
			for k := col; k < len(m[r]); k++ {
				m[r][k] -= float64(f * m[col][k])
			}
		}
		if invert {
			for k := len(m[col]) - 1; k >= col; k-- {
				m[col][k] /= pivot
			}
		}
	}
	return det, singular
}

func square(c *Call, v Value) ([][]float64, ErrorCode) {
	m, code := c.matrix(v)
	if code == 0 && len(m) != len(m[0]) {
		code = ErrorValueError
	}
	return m, code
}

func mdeterm(c *Call, args []Value) Value {
	m, code := square(c, args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	det, _ := c.eliminate(m, false)
	return NumberValue(det)
}

func minverse(c *Call, args []Value) Value {
	m, code := square(c, args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	n := len(m)
	c.Step(n * n)
	for r := range m {
		row := make([]float64, 2*n)
		copy(row, m[r])
		row[n+r] = 1
		m[r] = row
	}
	if _, singular := c.eliminate(m, true); singular {
		return numError
	}
	for r := range m {
		m[r] = m[r][n:]
	}
	return c.numbersArray(m)
}

func (c *Call) identity(x float64) Value {
	n := math.Trunc(x)
	if n < 1 || n > MaxColumns {
		return ErrorValue(ErrorValueError)
	}
	out := c.NewArray(int(n), int(n))
	for i := range out.data {
		out.data[i] = NumberValue(0)
	}
	for i := range int(n) {
		out.data[i*int(n)+i] = NumberValue(1)
	}
	return ArrayValue(out)
}

func init() {
	list := []ArgKind{ArgAny}
	arrays := []ArgKind{ArgArray}
	register(
		Function{Name: "PRODUCT", MinArgs: 1, MaxArgs: 255, Params: list, Eval: product},
		Function{Name: "SUMSQ", MinArgs: 1, MaxArgs: 255, Params: list, Eval: sumSquares},
		Function{Name: "SUMPRODUCT", MinArgs: 1, MaxArgs: 255, Params: arrays, Eval: sumProduct},
		pairwise("SUMX2MY2", func(x, y float64) float64 { return float64(x*x) - float64(y*y) }),
		pairwise("SUMX2PY2", func(x, y float64) float64 { return float64(x*x) + float64(y*y) }),
		pairwise("SUMXMY2", func(x, y float64) float64 { d := x - y; return float64(d * d) }),
		Function{Name: "SERIESSUM", MinArgs: 4, MaxArgs: 4, Params: []ArgKind{ArgScalar, ArgScalar, ArgScalar, ArgAny}, HandlesErrors: true, Eval: seriesSum},
		Function{Name: "MMULT", MinArgs: 2, MaxArgs: 2, Params: arrays, Eval: mmult},
		Function{Name: "MDETERM", MinArgs: 1, MaxArgs: 1, Params: arrays, Eval: mdeterm},
		Function{Name: "MINVERSE", MinArgs: 1, MaxArgs: 1, Params: arrays, Eval: minverse},
		Function{Name: "MUNIT", MinArgs: 1, MaxArgs: 1, Eval: func(c *Call, args []Value) Value {
			f, code := c.Number(args[0])
			if code != 0 {
				return ErrorValue(code)
			}
			return c.identity(f)
		}},
	)
}
