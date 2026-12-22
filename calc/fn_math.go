package calc

import "math"

// Arithmetic, powers, logarithms and trigonometry.

// Excel reduces angles with the pi of the x87 unit, a little above pi, which
// shows where a result is near zero: SIN(PI()) is 1.22514845490862E-16.
const (
	halfPi = math.Pi / 2
	// halfPiRest is half that pi less halfPi.
	halfPiRest = 1.22514845490862001e-16 / 2
)

// sincos is math.Sincos with Excel's reduction of the angle.
func sincos(x float64) (sin, cos float64) {
	if math.Abs(x) <= math.Pi/4 {
		return math.Sincos(x)
	}
	k := math.Round(x / halfPi)
	if math.Abs(k) >= 1<<52 || math.IsNaN(k) {
		return math.Sincos(x)
	}
	// The fused multiply-add is exact, and the same on every processor.
	r := math.FMA(-k, halfPi, x) - float64(k*halfPiRest)
	s, c := math.Sincos(r)
	switch int64(k) & 3 {
	case 0:
		return s, c
	case 1:
		return c, -s
	case 2:
		return -s, -c
	}
	return -c, s
}

func sine(x float64) float64    { s, _ := sincos(x); return s }
func cosine(x float64) float64  { _, c := sincos(x); return c }
func tangent(x float64) float64 { s, c := sincos(x); return s / c }

// circular makes a trigonometric function, which Excel refuses from 2^27 on.
func circular(name string, f func(float64) float64) Function {
	return unary1(name, func(x float64) Value {
		if math.Abs(x) >= 1<<27 {
			return numError
		}
		return NumberValue(f(x))
	})
}

func plain(name string, f func(float64) float64) Function {
	return unary1(name, func(x float64) Value { return NumberValue(f(x)) })
}

// reciprocal makes 1/f(x), #DIV/0! where f is zero.
func reciprocal(name string, limit float64, f func(float64) float64) Function {
	return unary1(name, func(x float64) Value {
		if math.Abs(x) >= limit {
			return numError
		}
		y := f(x)
		if y == 0 {
			return ErrorValue(ErrorDiv0)
		}
		return NumberValue(1 / y)
	})
}

// positive makes a function that is #NUM! unless x > 0.
func positive(name string, f func(float64) float64) Function {
	return unary1(name, func(x float64) Value {
		if x <= 0 {
			return numError
		}
		return NumberValue(f(x))
	})
}

// log10 is exact for the powers of ten.
func log10(x float64) float64 {
	l := math.Log10(x)
	if n := math.Round(l); math.Abs(l-n) < 1e-9 && math.Pow(10, n) == x {
		return n
	}
	return l
}

func init() {
	register(
		plain("ABS", math.Abs),
		unary1("SIGN", func(x float64) Value {
			switch {
			case x > 0:
				return NumberValue(1)
			case x < 0:
				return NumberValue(-1)
			}
			return NumberValue(0)
		}),
		plain("SQRT", math.Sqrt), // NaN, and so #NUM!, below zero
		toolpak("SQRTPI", 1, 1, func(x []float64) Value { return NumberValue(math.Sqrt(float64(x[0] * math.Pi))) }),
		plain("EXP", math.Exp),
		positive("LN", math.Log),
		positive("LOG10", log10),
		numeric("LOG", 1, 2, func(x []float64) Value {
			b := arg(x, 1, 10)
			switch {
			case x[0] <= 0 || b <= 0:
				return numError
			case b == 1:
				return ErrorValue(ErrorDiv0)
			case b == 10:
				return NumberValue(log10(x[0]))
			}
			return NumberValue(math.Log(x[0]) / math.Log(b))
		}),
		numeric("PI", 0, 0, func([]float64) Value { return NumberValue(math.Pi) }),
		numeric("POWER", 2, 2, func(x []float64) Value { return Power(x[0], x[1]) }),
		numeric("DEGREES", 1, 1, func(x []float64) Value { return NumberValue(float64(x[0]*180) / math.Pi) }),
		numeric("RADIANS", 1, 1, func(x []float64) Value { return NumberValue(float64(x[0]*math.Pi) / 180) }),
		toolpak("QUOTIENT", 2, 2, func(x []float64) Value {
			if x[1] == 0 {
				return ErrorValue(ErrorDiv0)
			}
			return NumberValue(math.Trunc(x[0] / x[1]))
		}),
		numeric("MOD", 2, 2, func(x []float64) Value { return modulo(x[0], x[1]) }),

		circular("SIN", sine),
		circular("COS", cosine),
		circular("TAN", tangent),
		reciprocal("COT", 1<<27, tangent),
		reciprocal("SEC", 1<<27, cosine),
		reciprocal("CSC", 1<<27, sine),
		plain("SINH", math.Sinh),
		plain("COSH", math.Cosh),
		plain("TANH", math.Tanh),
		reciprocal("COTH", math.Inf(1), math.Tanh),
		reciprocal("SECH", math.Inf(1), math.Cosh),
		reciprocal("CSCH", math.Inf(1), math.Sinh),
		plain("ASIN", math.Asin),
		plain("ACOS", math.Acos),
		plain("ATAN", math.Atan),
		// As Excel computes it: ASINH(1E-20) is 0.
		plain("ASINH", func(x float64) float64 {
			y := math.Abs(x)
			if y > 1e150 {
				return math.Asinh(x)
			}
			return math.Copysign(math.Log(y+math.Sqrt(float64(y*y)+1)), x)
		}),
		plain("ACOSH", math.Acosh),
		unary1("ATANH", func(x float64) Value {
			if math.Abs(x) >= 1 {
				return numError
			}
			return NumberValue(math.Atanh(x))
		}),
		unary1("ACOT", func(x float64) Value {
			if x > 0 {
				return NumberValue(math.Atan(1 / x))
			}
			return NumberValue(math.Pi/2 - math.Atan(x))
		}),
		unary1("ACOTH", func(x float64) Value {
			if math.Abs(x) <= 1 {
				return numError
			}
			return NumberValue(math.Atanh(1 / x))
		}),
		numeric("ATAN2", 2, 2, func(x []float64) Value {
			if x[0] == 0 && x[1] == 0 {
				return ErrorValue(ErrorDiv0)
			}
			return NumberValue(math.Atan2(x[1], x[0]))
		}),
	)
}

// modulo is n - d*INT(n/d), which takes the sign of the divisor.
func modulo(n, d float64) Value {
	if d == 0 {
		return ErrorValue(ErrorDiv0)
	}
	q := math.Floor(n / d)
	if math.Abs(q) >= 1<<40 {
		return numError
	}
	r := math.FMA(-d, q, n)
	// A remainder within rounding of the divisor is a whole step.
	if math.Abs(r-d) <= math.Abs(n)*0x1p-52 {
		r = 0
	}
	return NumberValue(r)
}
