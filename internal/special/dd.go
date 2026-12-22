package special

import "math"

// Double-double arithmetic: a number is the unevaluated sum of two float64,
// which carries about 32 significant digits (Dekker, "A floating-point
// technique for extending the available precision", 1971). The distributions
// work in it so that their results are good to the last bit of a float64.

// DD is a double-double value. Hi is the value rounded to a float64.
type DD struct{ Hi, Lo float64 }

// Constants as double-doubles.
var (
	ln2       = DD{0.6931471805599453, 2.3190468138462996e-17}
	lnSqrt2Pi = DD{0.9189385332046728, -3.8782941580672414e-17}
	lnPi      = DD{1.1447298858494002, 1.0265951162707826e-17}
)

// D is x as a double-double.
func D(x float64) DD { return DD{x, 0} }

// Sum is a+b without rounding error.
func Sum(a, b float64) DD {
	s := a + b
	if math.IsInf(s, 0) {
		return DD{s, 0}
	}
	v := s - a
	return DD{s, (a - (s - v)) + (b - v)}
}

// Prod is a*b without rounding error.
func Prod(a, b float64) DD {
	p := float64(a * b)
	if math.IsInf(p, 0) {
		return DD{p, 0}
	}
	return DD{p, math.FMA(a, b, -p)}
}

// quickSum is Sum for |a| >= |b|.
func quickSum(a, b float64) DD {
	s := a + b
	if math.IsInf(s, 0) {
		return DD{s, 0}
	}
	return DD{s, b - (s - a)}
}

// Neg is -a.
func (a DD) Neg() DD { return DD{-a.Hi, -a.Lo} }

// Add is a+b.
func (a DD) Add(b DD) DD {
	s := Sum(a.Hi, b.Hi)
	t := Sum(a.Lo, b.Lo)
	s = quickSum(s.Hi, s.Lo+t.Hi)
	return quickSum(s.Hi, s.Lo+t.Lo)
}

// Sub is a-b.
func (a DD) Sub(b DD) DD { return a.Add(b.Neg()) }

// Plus is a+b for a float64 b.
func (a DD) Plus(b float64) DD {
	s := Sum(a.Hi, b)
	return quickSum(s.Hi, s.Lo+a.Lo)
}

// Mul is a*b.
func (a DD) Mul(b DD) DD {
	p := Prod(a.Hi, b.Hi)
	if math.IsInf(p.Hi, 0) {
		return p
	}
	return quickSum(p.Hi, p.Lo+(float64(a.Hi*b.Lo)+float64(a.Lo*b.Hi)))
}

// Times is a*b for a float64 b.
func (a DD) Times(b float64) DD {
	p := Prod(a.Hi, b)
	if math.IsInf(p.Hi, 0) {
		return p
	}
	return quickSum(p.Hi, p.Lo+float64(a.Lo*b))
}

// Div is a/b.
func (a DD) Div(b DD) DD {
	q1 := a.Hi / b.Hi
	if math.IsInf(q1, 0) || math.IsInf(b.Hi, 0) || q1 == 0 {
		return DD{q1, 0}
	}
	r := a.Sub(b.Times(q1))
	q2 := r.Hi / b.Hi
	r = r.Sub(b.Times(q2))
	return quickSum(q1, q2).Plus(r.Hi / b.Hi)
}

// Over is a/b for a float64 b.
func (a DD) Over(b float64) DD { return a.Div(D(b)) }

// Sqrt is the square root of a >= 0.
func (a DD) Sqrt() DD {
	s := math.Sqrt(a.Hi)
	if s == 0 || math.IsInf(s, 0) {
		return DD{s, 0}
	}
	return quickSum(s, a.Sub(Prod(s, s)).Hi/(2*s))
}

// Exp is e to the a.
func Exp(a DD) DD {
	switch {
	case a.Hi > 709.79:
		return DD{math.Inf(1), 0}
	case a.Hi < -745.2:
		return DD{}
	case math.IsNaN(a.Hi):
		return a
	}
	k := math.Round(a.Hi / math.Ln2)
	// e^a = 2^k (e^(r/512))^512 with |r| at most half of ln 2.
	r := a.Sub(ln2.Times(k))
	r = DD{r.Hi / 512, r.Lo / 512}
	// The series of e^r - 1, which keeps the digits of a small r.
	s := D(1)
	for n := 10; n > 1; n-- {
		s = r.Mul(s).Over(float64(n)).Plus(1)
	}
	s = r.Mul(s)
	for range 9 {
		s = s.Mul(s.Plus(2))
	}
	s = s.Plus(1)
	return DD{math.Ldexp(s.Hi, int(k)), math.Ldexp(s.Lo, int(k))}
}

// Expm1 is e to the a, less 1.
func Expm1(a DD) DD {
	if math.Abs(a.Hi) < 1e-5 {
		s := a.Over(24).Plus(1. / 6)
		s = a.Mul(s).Plus(0.5)
		s = a.Mul(s).Plus(1)
		return a.Mul(s)
	}
	return Exp(a).Plus(-1)
}

// Log is the natural logarithm of a > 0.
func Log(a DD) DD {
	if a.Hi <= 0 || math.IsInf(a.Hi, 0) || math.IsNaN(a.Hi) {
		return DD{math.Log(a.Hi), 0}
	}
	m, e := math.Frexp(a.Hi)
	x := DD{m, math.Ldexp(a.Lo, -e)}
	// One step of Newton's method on e^y = x doubles the digits.
	y := math.Log(m)
	r := x.Mul(Exp(D(-y))).Plus(-1)
	return ln2.Times(float64(e)).Add(r.Plus(float64(-r.Hi * r.Hi / 2)).Plus(y))
}

// Log1p is the natural logarithm of 1+a.
func Log1p(a DD) DD {
	if math.Abs(a.Hi) < 1e-9 {
		return a.Mul(a.Mul(a.Over(3).Plus(-0.5)).Plus(1))
	}
	return Log(a.Plus(1))
}

// Pow is a to the b for a > 0.
func Pow(a DD, b float64) DD { return Exp(Log(a).Times(b)) }

// Lgamma is the natural logarithm of the gamma function of x > 0 (DLMF
// 5.11.1, reached through the recurrence 5.5.1 for a small x).
func Lgamma(x DD) DD {
	shift := D(1)
	for x.Hi < 16 {
		shift = shift.Mul(x)
		x = x.Plus(1)
	}
	// The terms of DLMF 5.11.1 are B2k / (2k (2k-1) x^(2k-1)); all but the
	// first are small enough for a float64.
	y := 1 / float64(x.Hi*x.Hi)
	s := 43867.0 / 244188
	s = float64(s*y) - 3617.0/122400
	s = float64(s*y) + 1.0/156
	s = float64(s*y) - 691.0/360360
	s = float64(s*y) + 1.0/1188
	s = float64(s*y) - 1.0/1680
	s = float64(s*y) + 1.0/1260
	s = float64(s*y) - 1.0/360
	s = float64(s * y / x.Hi)
	g := Log(x).Mul(x.Plus(-0.5)).Sub(x).Add(lnSqrt2Pi).Add(D(1).Div(x.Times(12))).Plus(s)
	if shift.Hi != 1 {
		g = g.Sub(Log(shift))
	}
	return g
}

// pi2 is half of pi in three parts.
var pi2 = [3]float64{1.5707963267948966, 6.123233995736766e-17, -1.4973849048591698e-33}

// Sincos returns the sine and cosine of a. Past 2^20 turns they are those of
// the float64 nearest to a.
func Sincos(a DD) (sin, cos DD) {
	if !(math.Abs(a.Hi) < 1<<20) {
		s, c := math.Sincos(a.Hi)
		return D(s), D(c)
	}
	k := math.Round(a.Hi / pi2[0])
	r := a.Sub(Prod(k, pi2[0])).Sub(Prod(k, pi2[1])).Sub(Prod(k, pi2[2]))
	// The series of DLMF 4.19 for |r| up to pi/4.
	r2 := r.Mul(r).Neg()
	s, c := D(1), D(1)
	for n := 26; n > 1; n -= 2 {
		s = r2.Mul(s).Over(float64(n * (n + 1))).Plus(1)
		c = r2.Mul(c).Over(float64(n * (n - 1))).Plus(1)
	}
	s = r.Mul(s)
	switch int64(k) & 3 {
	case 1:
		return c, s.Neg()
	case 2:
		return s.Neg(), c.Neg()
	case 3:
		return c.Neg(), s
	}
	return s, c
}

// Sinhcosh returns the hyperbolic sine and cosine of a.
func Sinhcosh(a DD) (sinh, cosh DD) {
	x := a
	if a.Hi < 0 {
		x = a.Neg()
	}
	e := Exp(x)
	if math.IsInf(e.Hi, 0) {
		s, c := math.Sinh(a.Hi), math.Cosh(a.Hi)
		return D(s), D(c)
	}
	cosh = e.Add(D(1).Div(e)).Times(0.5)
	// e^x - e^-x cancels for a small x, which e^x - 1 does not.
	m := Expm1(x)
	sinh = m.Add(m.Div(m.Plus(1))).Times(0.5)
	if a.Hi < 0 {
		sinh = sinh.Neg()
	}
	return sinh, cosh
}

// Atan2 is the angle of the point (x, y).
func Atan2(y, x float64) DD {
	t := math.Atan2(y, x)
	// One step of Newton's method on the sine of the difference.
	s, c := Sincos(D(t))
	den := c.Times(x).Add(s.Times(y))
	if den.Hi == 0 || math.IsInf(den.Hi, 0) || math.IsNaN(den.Hi) {
		return D(t)
	}
	return c.Times(y).Sub(s.Times(x)).Div(den).Plus(t)
}

// Moments returns the mean of x and the sum of the squared deviations from
// it.
func Moments(x []float64) (mean, squares DD) {
	var sum DD
	for _, v := range x {
		sum = sum.Plus(v)
	}
	mean = sum.Over(float64(len(x)))
	for _, v := range x {
		d := D(v).Sub(mean)
		squares = squares.Add(d.Mul(d))
	}
	return mean, squares
}
