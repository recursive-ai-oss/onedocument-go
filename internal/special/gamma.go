// Package special holds the special functions and probability distributions
// behind the statistical and engineering worksheet functions. They are written
// from the formulas of the NIST Digital Library of Mathematical Functions
// (DLMF) and the papers named beside them.
//
// Arguments are assumed to be in the domain of each function; callers check
// them. Products that feed a sum are wrapped in float64() so that no compiler
// fuses them, which keeps results the same on every processor.
package special

import "math"

const (
	lnSqrt2Pi = 0.91893853320467274178032973640562
	sqrt2Pi   = 2.5066282746310005024157652848110
	epsilon   = 0x1p-53
	// maxTerms bounds every series and continued fraction. Those here need
	// about the square root of their largest parameter.
	maxTerms = 200000
)

// stirlingError is ln Γ(x) - (x-1/2) ln x + x - ln √(2π), the correction to
// Stirling's approximation (DLMF 5.11.1), for x > 0.
func stirlingError(x float64) float64 {
	if x < 15 {
		g, _ := math.Lgamma(x)
		return g - float64((x-0.5)*math.Log(x)) + x - lnSqrt2Pi
	}
	// The terms of DLMF 5.11.1 are B2k / (2k (2k-1) x^(2k-1)).
	y := 1 / float64(x*x)
	s := 1.0 / 156
	s = float64(s*y) - 691.0/360360
	s = float64(s*y) + 1.0/1188
	s = float64(s*y) - 1.0/1680
	s = float64(s*y) + 1.0/1260
	s = float64(s*y) - 1.0/360
	s = float64(s*y) + 1.0/12
	return s / x
}

// gammaKernel is x^a e^-x / Γ(a), computed without the cancellation that the
// logarithms of large values would bring.
func gammaKernel(a, x float64) float64 {
	if a < 10 {
		g, _ := math.Lgamma(a)
		return math.Exp(float64(a*math.Log(x)) - x - g)
	}
	return math.Exp(-deviance(a, x)-stirlingError(a)) * math.Sqrt(a) / sqrt2Pi
}

// deviance is a ln(a/x) + x - a, the term Loader calls bd0 ("Fast and accurate
// computation of binomial probabilities", 2000). Near a = x it uses his series.
func deviance(a, x float64) float64 {
	if math.Abs(a-x) < 0.1*(a+x) {
		v := (a - x) / (a + x)
		s := float64((a - x) * v)
		e := 2 * a * v
		v2 := float64(v * v)
		for j := 1; j < 1000; j++ {
			e = float64(e * v2)
			next := s + e/float64(2*j+1)
			if next == s {
				break
			}
			s = next
		}
		return s
	}
	return float64(a*math.Log(a/x)) + x - a
}

// GammaP is the regularised lower incomplete gamma function P(a,x) for a > 0
// and x >= 0.
func GammaP(a, x float64) float64 {
	if x <= 0 {
		return 0
	}
	if x < a+1 {
		return gammaSeries(a, x)
	}
	return 1 - gammaFraction(a, x)
}

// GammaQ is 1 - P(a,x), accurate when it is small.
func GammaQ(a, x float64) float64 {
	if x <= 0 {
		return 1
	}
	if x < a+1 {
		return 1 - gammaSeries(a, x)
	}
	return gammaFraction(a, x)
}

// gammaSeries is P(a,x) by DLMF 8.11.4.
func gammaSeries(a, x float64) float64 {
	term := 1 / a
	sum := term
	for n := 1; n < maxTerms; n++ {
		term = float64(term * (x / (a + float64(n))))
		sum += term
		if term < sum*epsilon {
			break
		}
	}
	return float64(sum * gammaKernel(a, x))
}

// gammaFraction is Q(a,x) by the continued fraction DLMF 8.9.2, evaluated
// with the modified Lentz algorithm.
func gammaFraction(a, x float64) float64 {
	const tiny = 1e-300
	b := x + 1 - a
	c := 1 / tiny
	d := 1 / b
	h := d
	for i := 1; i < maxTerms; i++ {
		an := float64(-float64(i) * (float64(i) - a))
		b += 2
		d = float64(an*d) + b
		if math.Abs(d) < tiny {
			d = tiny
		}
		c = b + an/c
		if math.Abs(c) < tiny {
			c = tiny
		}
		d = 1 / d
		delta := float64(d * c)
		h = float64(h * delta)
		if math.Abs(delta-1) <= 2*epsilon {
			break
		}
	}
	return float64(h * gammaKernel(a, x))
}

// GammaDensity is the density of the gamma distribution with shape a and
// scale 1 at x > 0.
func GammaDensity(a, x float64) float64 {
	return gammaKernel(a, x) / x
}

// GammaPInv returns x with P(a,x) = p, for 0 <= p < 1.
func GammaPInv(a, p float64) float64 {
	if p <= 0 {
		return 0
	}
	if p > 0.5 {
		return solve(func(x float64) bool { return GammaQ(a, x) <= 1-p }, math.MaxFloat64)
	}
	return solve(func(x float64) bool { return GammaP(a, x) >= p }, math.MaxFloat64)
}

// GammaQInv returns x with Q(a,x) = q, for 0 < q <= 1.
func GammaQInv(a, q float64) float64 {
	if q >= 1 {
		return 0
	}
	if q > 0.5 {
		return solve(func(x float64) bool { return GammaP(a, x) >= 1-q }, math.MaxFloat64)
	}
	return solve(func(x float64) bool { return GammaQ(a, x) <= q }, math.MaxFloat64)
}

// solve returns the least x in (0, max] for which reached is true, given that
// it is false below some point and true above. It halves the number of floats
// between the bounds, so it takes at most 64 steps.
func solve(reached func(float64) bool, max float64) float64 {
	lo, hi := uint64(0), math.Float64bits(max)
	for hi-lo > 1 {
		mid := lo + (hi-lo)/2
		if reached(math.Float64frombits(mid)) {
			hi = mid
		} else {
			lo = mid
		}
	}
	return math.Float64frombits(hi)
}
