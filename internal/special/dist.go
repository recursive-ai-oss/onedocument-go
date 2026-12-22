package special

import "math"

// NormalCDF is the standard normal distribution function (DLMF 7.2).
func NormalCDF(z float64) float64 {
	return 0.5 * math.Erfc(-z/math.Sqrt2)
}

// NormalDensity is the standard normal density.
func NormalDensity(z float64) float64 {
	return math.Exp(float64(-0.5*z)*z) / sqrt2Pi
}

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
		u := (NormalCDF(z) - q) / density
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

// TTails returns the probability that Student's t with df degrees of freedom
// exceeds |t| in either direction (DLMF 8.17 and Abramowitz and Stegun 26.7).
func TTails(t, df float64) float64 {
	t2 := float64(t * t)
	_, q := BetaBoth(0.5, df/2, t2/(df+t2), df/(df+t2))
	return q
}

// TCDF is the distribution function of Student's t.
func TCDF(t, df float64) float64 {
	half := TTails(t, df) / 2
	if t > 0 {
		return 1 - half
	}
	return half
}

// TDensity is the density of Student's t.
func TDensity(t, df float64) float64 {
	return math.Exp(float64(-(df+1)/2*math.Log1p(float64(t*t)/df))-logBeta(0.5, df/2)) / math.Sqrt(df)
}

// TTailsInv returns t >= 0 with TTails(t, df) = p, for 0 < p <= 1.
func TTailsInv(p, df float64) float64 {
	if p >= 1 {
		return 0
	}
	// Near 1 the complement is the accurate side.
	return solve(func(t float64) bool {
		t2 := float64(t * t)
		if math.IsInf(t2, 0) {
			return true
		}
		lower, upper := BetaBoth(0.5, df/2, t2/(df+t2), df/(df+t2))
		if p > 0.5 {
			return lower >= 1-p
		}
		return upper <= p
	}, math.MaxFloat64)
}

// FCDF returns the lower and upper tail probabilities of the F distribution
// at x >= 0.
func FCDF(x, d1, d2 float64) (lower, upper float64) {
	u := float64(d1 * x)
	return BetaBoth(d1/2, d2/2, u/(u+d2), d2/(u+d2))
}

// FDensity is the density of the F distribution at x > 0.
func FDensity(x, d1, d2 float64) float64 {
	u := float64(d1 * x)
	return betaKernel(d1/2, d2/2, u/(u+d2), d2/(u+d2)) / x
}

// FUpperInv returns x with the upper tail equal to p, for 0 < p <= 1.
func FUpperInv(p, d1, d2 float64) float64 {
	if p >= 1 {
		return 0
	}
	return solve(func(x float64) bool {
		l, u := FCDF(x, d1, d2)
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
	return solve(func(x float64) bool { l, _ := FCDF(x, d1, d2); return l >= p }, math.MaxFloat64)
}

// Binomial is the probability of k successes in n trials of probability p,
// by Loader's saddle point method (2000). k and n are whole numbers with
// 0 <= k <= n.
func Binomial(k, n, p float64) float64 {
	q := 1 - p
	switch {
	case p == 0:
		return indicator(k == 0)
	case q == 0:
		return indicator(k == n)
	case k == 0:
		return math.Exp(float64(n * math.Log1p(-p)))
	case k == n:
		return math.Exp(float64(n * math.Log(p)))
	}
	// For moderate n the plain product loses the fewest digits.
	if n <= 1000 {
		c := 1.0
		for i := 1.0; i <= min(k, n-k); i++ {
			c = float64(c*(n-min(k, n-k)+i)) / i
		}
		a, b := math.Pow(p, k), math.Exp(float64((n-k)*math.Log1p(-p)))
		if c < 1e300 && a > 1e-280 && b > 1e-280 {
			return float64(float64(c*a) * b)
		}
	}
	l := stirlingError(n) - stirlingError(k) - stirlingError(n-k) -
		deviance(k, float64(n*p)) - deviance(n-k, float64(n*q))
	return math.Exp(l) * math.Sqrt(n/(float64(2*math.Pi*k)*(n-k)))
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
	_, upper := BetaBoth(k+1, n-k, p, 1-p)
	return upper
}

// Poisson is the probability of k events when the mean is m > 0.
func Poisson(k, m float64) float64 {
	if k == 0 {
		return math.Exp(-m)
	}
	return math.Exp(-stirlingError(k)-deviance(k, m)) / (sqrt2Pi * math.Sqrt(k))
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
