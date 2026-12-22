package special

import "math"

// NormalCDFOf is the standard normal distribution function, through the
// incomplete gamma function (DLMF 7.11.1).
func NormalCDFOf(z DD) DD {
	p, q := gammaBoth(0.5, z.Mul(z).Times(0.5))
	half := q.Times(0.5)
	if z.Hi < 0 {
		return half
	}
	return p.Times(0.5).Plus(0.5)
}

// NormalCDF is the standard normal distribution function (DLMF 7.2).
func NormalCDF(z float64) float64 { return NormalCDFOf(D(z)).Hi }

// NormalDensityOf is the standard normal density.
func NormalDensityOf(z DD) DD { return Exp(z.Mul(z).Times(-0.5).Sub(lnSqrt2Pi)) }

// NormalDensity is the standard normal density.
func NormalDensity(z float64) float64 { return NormalDensityOf(D(z)).Hi }

// NormalInv is the inverse of NormalCDF for 0 < p < 1. It starts from the
// approximation 26.2.23 of Abramowitz and Stegun and refines it with Halley's
// method.
func NormalInv(p float64) float64 {
	if p == 0.5 {
		return 0
	}
	q := min(p, 1-p)
	t := math.Sqrt(-2 * math.Log(q))
	num := 2.515517 + float64(t*(0.802853+float64(t*0.010328)))
	den := 1 + float64(t*(1.432788+float64(t*(0.189269+float64(t*0.001308)))))
	z := -(t - num/den) // of the lower tail
	for range 6 {
		density := NormalDensity(z)
		if density == 0 {
			break
		}
		u := NormalCDFOf(D(z)).Plus(-q).Hi / density
		step := u / (1 + float64(z*u)/2)
		z -= step
		if math.Abs(step) <= math.Abs(z)*1e-16 {
			break
		}
	}
	if p > 0.5 {
		return -z
	}
	return z
}

// TTailsOf returns the probability that Student's t with df degrees of
// freedom exceeds |t| in either direction (DLMF 8.17 and Abramowitz and
// Stegun 26.7).
func TTailsOf(t DD, df float64) DD {
	t2 := t.Mul(t)
	if math.IsInf(t2.Hi, 0) {
		return D(0)
	}
	sum := t2.Plus(df)
	_, q := BetaBoth(0.5, df/2, t2.Div(sum), D(df).Div(sum))
	return q
}

// TTails is TTailsOf in float64.
func TTails(t, df float64) float64 { return TTailsOf(D(t), df).Hi }

// TCDF is the distribution function of Student's t.
func TCDF(t, df float64) float64 {
	half := TTailsOf(D(t), df).Times(0.5)
	if t > 0 {
		return D(1).Sub(half).Hi
	}
	return half.Hi
}

// TDensity is the density of Student's t.
func TDensity(t, df float64) float64 {
	half := Sum(df, 1).Times(0.5)
	l := Lgamma(half).Sub(Lgamma(D(df / 2))).Sub(lnPi.Add(Log(D(df))).Times(0.5))
	return Exp(l.Sub(half.Mul(Log1p(Prod(t, t).Over(df))))).Hi
}

// TTailsInv returns t >= 0 with TTails(t, df) = p, for 0 < p <= 1.
func TTailsInv(p, df float64) float64 {
	if p >= 1 {
		return 0
	}
	// Near 1 the complement is the accurate side.
	return solve(func(t float64) bool {
		t2 := Prod(t, t)
		if math.IsInf(t2.Hi, 0) {
			return true
		}
		sum := t2.Plus(df)
		lower, upper := BetaBoth(0.5, df/2, t2.Div(sum), D(df).Div(sum))
		if p > 0.5 {
			return lower.Hi >= 1-p
		}
		return upper.Hi <= p
	}, math.MaxFloat64)
}

// fArgs returns d1x/(d1x+d2) and its complement.
func fArgs(x DD, d1, d2 float64) (DD, DD) {
	u := x.Times(d1)
	sum := u.Plus(d2)
	return u.Div(sum), D(d2).Div(sum)
}

// FCDF returns the lower and upper tail probabilities of the F distribution
// at x >= 0.
func FCDF(x DD, d1, d2 float64) (lower, upper float64) {
	y, z := fArgs(x, d1, d2)
	l, u := BetaBoth(d1/2, d2/2, y, z)
	return l.Hi, u.Hi
}

// FDensity is the density of the F distribution at x > 0.
func FDensity(x, d1, d2 float64) float64 {
	y, z := fArgs(D(x), d1, d2)
	return betaKernel(d1/2, d2/2, y, z).Over(x).Hi
}

// FUpperInv returns x with the upper tail equal to p, for 0 < p <= 1.
func FUpperInv(p, d1, d2 float64) float64 {
	if p >= 1 {
		return 0
	}
	return solve(func(x float64) bool {
		l, u := FCDF(D(x), d1, d2)
		if p > 0.5 {
			return l >= 1-p
		}
		return u <= p
	}, math.MaxFloat64)
}

// FLowerInv returns x with the lower tail equal to p, for 0 <= p < 1.
func FLowerInv(p, d1, d2 float64) float64 {
	if p <= 0 {
		return 0
	}
	return solve(func(x float64) bool { l, _ := FCDF(D(x), d1, d2); return l >= p }, math.MaxFloat64)
}

// logChoose is the logarithm of the number of ways to choose k of n.
func logChoose(n, k float64) DD {
	return Lgamma(Sum(n, 1)).Sub(Lgamma(Sum(k, 1))).Sub(Lgamma(Sum(n-k, 1)))
}

// logBinomial is the logarithm of the binomial probability for 0 < p < 1.
func logBinomial(k, n, p float64) DD {
	l := Log(D(p)).Times(k).Add(Log1p(D(-p)).Times(n - k))
	if k != 0 && k != n {
		l = l.Add(logChoose(n, k))
	}
	return l
}

// Binomial is the probability of k successes in n trials of probability p.
// k and n are whole numbers with 0 <= k <= n.
func Binomial(k, n, p float64) DD {
	switch {
	case p == 0:
		return D(indicator(k == 0))
	case p == 1:
		return D(indicator(k == n))
	}
	return Exp(logBinomial(k, n, p))
}

// BinomialCDF is the probability of at most k successes in n trials.
func BinomialCDF(k, n, p float64) float64 {
	if k >= n {
		return 1
	}
	if k < 0 {
		return 0
	}
	// DLMF 8.17.5.
	_, upper := BetaBoth(k+1, n-k, D(p), Sum(1, -p))
	return upper.Hi
}

// NegativeBinomial is the probability of f failures before success number s,
// for 0 < p < 1.
func NegativeBinomial(f, s, p float64) float64 {
	l := Log(D(p)).Times(s).Add(Log1p(D(-p)).Times(f))
	if f != 0 {
		l = l.Add(logChoose(f+s-1, f))
	}
	return Exp(l).Hi
}

// Hypergeometric is the probability of k successes in a sample of n from a
// population of size with the given number of successes, for a k that is
// possible.
func Hypergeometric(k, n, successes, size float64) DD {
	return Exp(logChoose(successes, k).Add(logChoose(size-successes, n-k)).Sub(logChoose(size, n)))
}

// Poisson is the probability of k events when the mean is m > 0.
func Poisson(k, m float64) float64 {
	return Exp(Log(D(m)).Times(k).Plus(-m).Sub(Lgamma(Sum(k, 1)))).Hi
}

// PoissonCDF is the probability of at most k events when the mean is m.
func PoissonCDF(k, m float64) float64 {
	return GammaQ(k+1, m)
}

func indicator(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
