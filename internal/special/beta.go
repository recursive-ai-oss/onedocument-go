package special

import "math"

// betaKernel is x^a y^b / B(a,b), where y = 1-x.
func betaKernel(a, b, x, y float64) float64 {
	if a < 10 || b < 10 {
		lx, ly := math.Log(x), math.Log(y)
		if x > 0.5 {
			lx = math.Log1p(-y)
		} else {
			ly = math.Log1p(-x)
		}
		return math.Exp(float64(a*lx) + float64(b*ly) - logBeta(a, b))
	}
	n := a + b
	t := -deviance(a, float64(n*x)) - deviance(b, float64(n*y))
	t += stirlingError(n) - stirlingError(a) - stirlingError(b)
	return math.Exp(t) * math.Sqrt(a/n*b) / sqrt2Pi
}

// logBeta is ln B(a,b). When one parameter is large, the difference of the two
// large logarithms is taken from Stirling's formula.
func logBeta(a, b float64) float64 {
	if a > b {
		a, b = b, a
	}
	ga, _ := math.Lgamma(a)
	if b < 10 {
		gb, _ := math.Lgamma(b)
		gab, _ := math.Lgamma(a + b)
		return ga + gb - gab
	}
	// ln Γ(b) - ln Γ(a+b)
	d := float64((b-0.5)*math.Log1p(-a/(a+b))) - float64(a*math.Log(a+b)) + a + stirlingError(b) - stirlingError(a+b)
	return ga + d
}

// BetaI is the regularised incomplete beta function I_x(a,b) for a, b > 0 and
// 0 <= x <= 1.
func BetaI(a, b, x float64) float64 {
	i, _ := BetaBoth(a, b, x, 1-x)
	return i
}

// BetaBoth returns I_x(a,b) and its complement. Pass y = 1-x computed without
// rounding loss where possible; the smaller result is then accurate.
func BetaBoth(a, b, x, y float64) (float64, float64) {
	if x <= 0 {
		return 0, 1
	}
	if y <= 0 {
		return 1, 0
	}
	if x > (a+1)/(a+b+2) {
		c := float64(betaKernel(b, a, y, x)*betaFraction(b, a, y)) / b
		return 1 - c, c
	}
	i := float64(betaKernel(a, b, x, y)*betaFraction(a, b, x)) / a
	return i, 1 - i
}

// betaFraction is the continued fraction of DLMF 8.17.22.
func betaFraction(a, b, x float64) float64 {
	const tiny = 1e-300
	c := 1.0
	d := 1 - float64((a+b)*x)/(a+1)
	if math.Abs(d) < tiny {
		d = tiny
	}
	d = 1 / d
	h := d
	for m := 1; m < maxTerms; m++ {
		fm := float64(m)
		m2 := a + float64(2*m)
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
		step(fm * (b - fm) / float64((m2-1)*m2) * x)
		if delta := step(-(a + fm) * (a + b + fm) / float64(m2*(m2+1)) * x); math.Abs(delta-1) <= 2*epsilon {
			break
		}
	}
	return h
}

// BetaDensity is the density of the beta distribution at 0 < x < 1.
func BetaDensity(a, b, x float64) float64 {
	return betaKernel(a, b, x, 1-x) / float64(x*(1-x))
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
