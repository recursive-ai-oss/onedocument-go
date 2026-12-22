package special

import "math"

// betaKernel is x^a y^b / B(a,b), where y = 1-x.
func betaKernel(a, b float64, x, y DD) DD {
	lbeta := Lgamma(D(a)).Add(Lgamma(D(b))).Sub(Lgamma(Sum(a, b)))
	return Exp(Log(x).Times(a).Add(Log(y).Times(b)).Sub(lbeta))
}

// BetaI is the regularised incomplete beta function I_x(a,b) for a, b > 0 and
// 0 <= x <= 1.
func BetaI(a, b, x float64) float64 {
	i, _ := BetaBoth(a, b, D(x), Sum(1, -x))
	return i.Hi
}

// BetaBoth returns I_x(a,b) and its complement, given x and y = 1-x, each
// computed without rounding loss; the smaller result is then accurate.
func BetaBoth(a, b float64, x, y DD) (DD, DD) {
	if x.Hi <= 0 {
		return D(0), D(1)
	}
	if y.Hi <= 0 {
		return D(1), D(0)
	}
	if x.Hi > (a+1)/(a+b+2) {
		c := betaKernel(b, a, y, x).Mul(betaFraction(b, a, y)).Over(b)
		return D(1).Sub(c), c
	}
	i := betaKernel(a, b, x, y).Mul(betaFraction(a, b, x)).Over(a)
	return i, D(1).Sub(i)
}

// betaFraction is the continued fraction of DLMF 8.17.22.
func betaFraction(a, b float64, x DD) DD {
	const tiny = 1e-300
	if a > preciseLimit || b > preciseLimit {
		return D(betaFractionFloat(a, b, x.Hi))
	}
	c := D(1)
	d := D(1).Sub(Sum(a, b).Mul(x).Div(Sum(a, 1)))
	if math.Abs(d.Hi) < tiny {
		d = D(tiny)
	}
	d = D(1).Div(d)
	h := d
	step := func(an DD) float64 {
		d = an.Mul(d).Plus(1)
		if math.Abs(d.Hi) < tiny {
			d = D(tiny)
		}
		c = an.Div(c).Plus(1)
		if math.Abs(c.Hi) < tiny {
			c = D(tiny)
		}
		d = D(1).Div(d)
		delta := d.Mul(c)
		h = h.Mul(delta)
		return delta.Plus(-1).Hi
	}
	for m := 1; m < maxTerms; m++ {
		fm := float64(m)
		m2 := Sum(a, 2*fm)
		step(Sum(b, -fm).Times(fm).Mul(x).Div(m2.Plus(-1).Mul(m2)))
		if delta := step(Sum(a, fm).Mul(Sum(a, b).Plus(fm)).Mul(x).Div(m2.Mul(m2.Plus(1))).Neg()); math.Abs(delta) <= converged {
			break
		}
	}
	return h
}

// betaFractionFloat is betaFraction in float64, for parameters so large that
// it takes thousands of terms.
func betaFractionFloat(a, b, x float64) float64 {
	const tiny = 1e-300
	c := 1.0
	d := 1 - float64((a+b)*x)/(a+1)
	if math.Abs(d) < tiny {
		d = tiny
	}
	d = 1 / d
	h := d
	step := func(an float64) float64 {
		d = 1 + float64(an*d)
		if math.Abs(d) < tiny {
			d = tiny
		}
		c = 1 + an/c
		if math.Abs(c) < tiny {
			c = tiny
		}
		d = 1 / d
		delta := float64(d * c)
		h = float64(h * delta)
		return delta
	}
	for m := 1; m < maxTerms; m++ {
		fm := float64(m)
		m2 := a + float64(2*m)
		step(fm * (b - fm) / float64((m2-1)*m2) * x)
		if delta := step(-(a + fm) * (a + b + fm) / float64(m2*(m2+1)) * x); math.Abs(delta-1) <= 2*epsilon {
			break
		}
	}
	return h
}

// BetaDensity is the density of the beta distribution at 0 < x < 1, given x
// and y = 1-x.
func BetaDensity(a, b float64, x, y DD) DD {
	return betaKernel(a, b, x, y).Div(x.Mul(y))
}

// BetaInv returns x with I_x(a,b) = p, for 0 <= p <= 1.
func BetaInv(a, b, p float64) float64 {
	switch {
	case p <= 0:
		return 0
	case p >= 1:
		return 1
	}
	return solve(func(x float64) bool { return BetaI(a, b, x) >= p }, 1)
}
