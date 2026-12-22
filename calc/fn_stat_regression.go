package calc

import (
	"math"

	"recursiveai.org/go/onedocument/internal/special"
)

// Correlation, linear regression and significance tests.

// line holds the sums of a set of pairs about their means.
type line struct {
	n                int
	meanX, meanY     float64
	sumXX, sumYY, xy float64
}

// lineOf reads known values pair by pair. Pairs with anything but two numbers
// are left out.
func (c *Call) lineOf(x, y Value) (line, ErrorCode) {
	var xs, ys []float64
	n, code := c.pairs(x, y, func(a, b float64) { xs, ys = append(xs, a), append(ys, b) })
	if code != 0 {
		return line{}, code
	}
	l := line{n: n, meanX: meanOf(xs), meanY: meanOf(ys)}
	for i, a := range xs {
		dx, dy := a-l.meanX, ys[i]-l.meanY
		l.sumXX += float64(dx * dx)
		l.sumYY += float64(dy * dy)
		l.xy += float64(dx * dy)
	}
	return l, 0
}

// ofPairs makes a function of two sets of values.
func ofPairs(name string, eval func(l line) Value) Function {
	return Function{Name: name, MinArgs: 2, MaxArgs: 2, Params: []ArgKind{ArgArray}, Eval: func(c *Call, args []Value) Value {
		// The first argument holds the y values where the order matters.
		l, code := c.lineOf(args[1], args[0])
		if code != 0 {
			return ErrorValue(code)
		}
		return eval(l)
	}}
}

func (l line) correlation() (float64, ErrorCode) {
	if l.n < 2 || l.sumXX == 0 || l.sumYY == 0 {
		return 0, ErrorDiv0
	}
	return max(-1, min(1, l.xy/math.Sqrt(float64(l.sumXX*l.sumYY)))), 0
}

func correlation(square bool) func(line) Value {
	return func(l line) Value {
		r, code := l.correlation()
		if code != 0 {
			return ErrorValue(code)
		}
		if square {
			r = float64(r * r)
		}
		return NumberValue(r)
	}
}

func (l line) slope() (float64, ErrorCode) {
	if l.sumXX == 0 {
		return 0, ErrorDiv0
	}
	return l.xy / l.sumXX, 0
}

func slope(l line) Value {
	m, code := l.slope()
	if code != 0 {
		return ErrorValue(code)
	}
	return NumberValue(m)
}

func intercept(l line) Value {
	m, code := l.slope()
	if code != 0 {
		return ErrorValue(code)
	}
	return NumberValue(l.meanY - float64(m*l.meanX))
}

// standardError is that of the y values predicted by the line.
func standardError(l line) Value {
	if l.n < 3 || l.sumXX == 0 {
		return ErrorValue(ErrorDiv0)
	}
	rest := l.sumYY - float64(l.xy*l.xy)/l.sumXX
	return NumberValue(math.Sqrt(max(rest, 0) / float64(l.n-2)))
}

func forecast(c *Call, args []Value) Value {
	l, code := c.lineOf(args[2], args[1])
	return c.Lift(func(a []Value) Value {
		x, xcode := c.Number(a[0])
		if xcode != 0 {
			return ErrorValue(xcode)
		}
		if code != 0 {
			return ErrorValue(code)
		}
		m, code := l.slope()
		if code != 0 {
			return ErrorValue(code)
		}
		return NumberValue(l.meanY + float64(m*(x-l.meanX)))
	}, args[0])
}

// zTest is the chance that the mean of a sample from a population with mean x
// would be greater than the sample's.
func zTest(c *Call, args []Value) Value {
	// The number is read before the data.
	x, code := c.Number(c.operand(args[1]))
	if code != 0 {
		return ErrorValue(code)
	}
	data, code := c.collect(args[:1])
	if code != 0 {
		return ErrorValue(code)
	}
	var sigma float64
	given := len(args) > 2 && !args[2].missing
	if given {
		if sigma, code = c.Number(c.operand(args[2])); code != 0 {
			return ErrorValue(code)
		}
	}
	if len(data) == 0 {
		return ErrorValue(ErrorNA)
	}
	if !given {
		v := deviation(data, 1)
		if v.kind != KindNumber {
			return v
		}
		sigma = v.num
		if sigma == 0 {
			return ErrorValue(ErrorDiv0)
		}
	}
	if sigma <= 0 {
		return numError
	}
	mean, squares := special.Moments(data)
	spread := special.D(sigma)
	if !given {
		spread = squares.Over(float64(len(data) - 1)).Sqrt()
	}
	z := mean.Plus(-x).Div(spread.Div(special.D(float64(len(data))).Sqrt()))
	return NumberValue(special.NormalCDFOf(z.Neg()).Hi)
}

// tTest is the chance of Student's t-test: paired, of two samples with one
// variance, or with their own (Welch).
func tTest(c *Call, args []Value) Value {
	var head [2]float64
	for i := range head {
		f, code := c.Number(c.operand(args[2+i]))
		if code != 0 {
			return ErrorValue(code)
		}
		head[i] = math.Trunc(f)
	}
	tails, kind := head[0], head[1]
	if (tails != 1 && tails != 2) || kind < 1 || kind > 3 {
		return numError
	}
	var (
		t  special.DD
		df float64
	)
	if kind == 1 {
		var d []float64
		if _, code := c.pairs(args[0], args[1], func(a, b float64) { d = append(d, a-b) }); code != 0 {
			return ErrorValue(code)
		}
		if len(d) < 2 {
			return ErrorValue(ErrorDiv0)
		}
		mean, squares := special.Moments(d)
		if squares.Hi == 0 {
			return ErrorValue(ErrorDiv0)
		}
		n := float64(len(d))
		t, df = mean.Div(squares.Over(n-1).Over(n).Sqrt()), n-1
	} else {
		x, code := c.collect(args[:1])
		if code != 0 {
			return ErrorValue(code)
		}
		y, code := c.collect(args[1:2])
		if code != 0 {
			return ErrorValue(code)
		}
		if len(x) < 2 || len(y) < 2 {
			return ErrorValue(ErrorDiv0)
		}
		mx, sx := special.Moments(x)
		my, sy := special.Moments(y)
		n, m := float64(len(x)), float64(len(y))
		var se2 special.DD
		if kind == 2 {
			df = n + m - 2
			se2 = sx.Add(sy).Over(df).Mul(special.D(1).Over(n).Add(special.D(1).Over(m)))
		} else {
			a, b := sx.Over(n-1).Over(n), sy.Over(m-1).Over(m)
			se2 = a.Add(b)
			df = se2.Mul(se2).Div(a.Mul(a).Over(n - 1).Add(b.Mul(b).Over(m - 1))).Hi
		}
		if se2.Hi == 0 {
			return ErrorValue(ErrorDiv0)
		}
		t = mx.Sub(my).Div(se2.Sqrt())
	}
	if t.Hi < 0 {
		t = t.Neg()
	}
	return NumberValue(special.TTailsOf(t, df).Times(tails / 2).Hi)
}

// fTest is the two-tailed chance that two samples have the same variance.
func fTest(c *Call, args []Value) Value {
	var n [2]float64
	var v [2]special.DD
	var samples [2][]float64
	// An error in either sample comes before a sample that does not vary.
	for i := range 2 {
		x, code := c.collect(args[i : i+1])
		if code != 0 {
			return ErrorValue(code)
		}
		samples[i] = x
	}
	for i, x := range samples {
		s := variance(x, 1)
		if s.kind != KindNumber {
			return s
		}
		if s.num == 0 {
			return ErrorValue(ErrorDiv0)
		}
		n[i] = float64(len(x))
		_, squares := special.Moments(x)
		v[i] = squares.Over(n[i] - 1)
	}
	lower, upper := special.FCDF(v[0].Div(v[1]), n[0]-1, n[1]-1)
	return NumberValue(min(1, 2*min(lower, upper)))
}

// chiSquareTest compares observed with expected frequencies.
func chiSquareTest(c *Call, args []Value) Value {
	a, e := asArray(args[0]), asArray(args[1])
	if a.rows != e.rows || a.cols != e.cols || len(a.data) == 1 {
		return ErrorValue(ErrorNA)
	}
	c.Step(len(a.data))
	sum := 0.0
	for i, x := range a.data {
		y := e.data[i]
		switch {
		case x.kind == KindError:
			return x
		case y.kind == KindError:
			return y
		case x.kind != KindNumber || y.kind != KindNumber:
			continue
		case y.num == 0:
			return ErrorValue(ErrorDiv0)
		case y.num < 0 || x.num < 0:
			return numError
		}
		d := x.num - y.num
		sum += float64(d*d) / y.num
	}
	df := (a.rows - 1) * (a.cols - 1)
	if a.rows == 1 || a.cols == 1 {
		df = len(a.data) - 1
	}
	return NumberValue(special.GammaQ(float64(df)/2, sum/2))
}

func init() {
	covariance := func(lost int) func(line) Value {
		return func(l line) Value {
			if l.n <= lost {
				return ErrorValue(ErrorDiv0)
			}
			return NumberValue(l.xy / float64(l.n-lost))
		}
	}
	register(
		ofPairs("CORREL", correlation(false)),
		ofPairs("PEARSON", correlation(false)),
		ofPairs("RSQ", correlation(true)),
		ofPairs("COVAR", covariance(0)),
		ofPairs("COVARIANCE.P", covariance(0)),
		ofPairs("COVARIANCE.S", covariance(1)),
		ofPairs("SLOPE", slope),
		ofPairs("INTERCEPT", intercept),
		ofPairs("STEYX", standardError),
	)
	for _, name := range []string{"FORECAST", "FORECAST.LINEAR"} {
		register(Function{Name: name, MinArgs: 3, MaxArgs: 3, Params: []ArgKind{ArgAny, ArgArray, ArgArray}, Eval: forecast})
	}
	for _, name := range []string{"Z.TEST", "ZTEST"} {
		register(Function{Name: name, MinArgs: 2, MaxArgs: 3, Params: []ArgKind{ArgAny}, Eval: zTest})
	}
	for _, name := range []string{"T.TEST", "TTEST"} {
		register(Function{Name: name, MinArgs: 4, MaxArgs: 4, Params: []ArgKind{ArgArray, ArgArray, ArgAny, ArgAny}, Eval: tTest})
	}
	for _, name := range []string{"F.TEST", "FTEST"} {
		register(Function{Name: name, MinArgs: 2, MaxArgs: 2, Params: []ArgKind{ArgAny}, Eval: fTest})
	}
	for _, name := range []string{"CHISQ.TEST", "CHITEST"} {
		register(Function{Name: name, MinArgs: 2, MaxArgs: 2, Params: []ArgKind{ArgArray}, Eval: chiSquareTest})
	}
}
