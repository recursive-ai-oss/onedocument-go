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
	sqrt2Pi = 2.5066282746310005024157652848110
	epsilon = 0x1p-53
	// maxTerms bounds every series and continued fraction. Those here need
	// about the square root of their largest parameter.
	maxTerms = 200000
	// Past this parameter a series or fraction has thousands of terms, and
	// they are summed in float64 to bound the time taken.
	preciseLimit = 1e5
	// converged is where a double-double series or fraction stops.
	converged = 1e-22
)

// gammaKernel is x^a e^-x / Γ(a).
func gammaKernel(a float64, x DD) DD {
	return Exp(Log(x).Times(a).Sub(x).Sub(Lgamma(D(a))))
}

// gammaBoth returns the regularised incomplete gamma functions P(a,x) and
// Q(a,x) = 1-P(a,x); the smaller of the two is the accurate one.
func gammaBoth(a float64, x DD) (p, q DD) {
	switch {
	case x.Hi <= 0:
		return D(0), D(1)
	case math.IsInf(x.Hi, 0):
		return D(1), D(0)
	case x.Hi < a+1:
		p = gammaSeries(a, x)
		return p, D(1).Sub(p)
	}
	q = gammaFraction(a, x)
	return D(1).Sub(q), q
}

// GammaP is the regularised lower incomplete gamma function P(a,x) for a > 0
// and x >= 0.
func GammaP(a, x float64) float64 {
	p, _ := gammaBoth(a, D(x))
	return p.Hi
}

// GammaPOf is GammaP of a double-double x.
func GammaPOf(a float64, x DD) float64 {
	p, _ := gammaBoth(a, x)
	return p.Hi
}

// GammaQ is 1 - P(a,x), accurate when it is small.
func GammaQ(a, x float64) float64 {
	_, q := gammaBoth(a, D(x))
	return q.Hi
}

// GammaQOf is GammaQ of a double-double x.
func GammaQOf(a float64, x DD) float64 {
	_, q := gammaBoth(a, x)
	return q.Hi
}

// gammaSeries is P(a,x) by DLMF 8.11.4.
func gammaSeries(a float64, x DD) DD {
	k := gammaKernel(a, x)
	if a > preciseLimit {
		// Near x = a the series takes some 8.5 times the square root of a.
		term := 1 / a
		sum := term
		for n := 1; n < 8*maxTerms; n++ {
			term = float64(term * (x.Hi / (a + float64(n))))
			sum += term
			if term < sum*epsilon {
				break
			}
		}
		return k.Times(sum)
	}
	term := D(1).Over(a)
	sum := term
	for n := 1; n < maxTerms; n++ {
		term = term.Mul(x.Div(Sum(a, float64(n))))
		sum = sum.Add(term)
		if term.Hi < sum.Hi*converged {
			break
		}
	}
	return sum.Mul(k)
}

// gammaFraction is Q(a,x) by the continued fraction DLMF 8.9.2, evaluated
// with the modified Lentz algorithm.
func gammaFraction(a float64, x DD) DD {
	const tiny = 1e-300
	k := gammaKernel(a, x)
	if k.Hi == 0 {
		return k
	}
	if a > preciseLimit {
		return k.Times(gammaFractionFloat(a, x.Hi))
	}
	b := x.Plus(1 - a)
	c := D(1 / tiny)
	d := D(1).Div(b)
	h := d
	for i := 1; i < maxTerms; i++ {
		an := Sum(float64(i), -a).Times(-float64(i))
		b = b.Plus(2)
		d = an.Mul(d).Add(b)
		if math.Abs(d.Hi) < tiny {
			d = D(tiny)
		}
		c = b.Add(an.Div(c))
		if math.Abs(c.Hi) < tiny {
			c = D(tiny)
		}
		d = D(1).Div(d)
		delta := d.Mul(c)
		h = h.Mul(delta)
		if math.Abs(delta.Plus(-1).Hi) <= converged {
			break
		}
	}
	return h.Mul(k)
}

// gammaFractionFloat is the fraction of gammaFraction in float64, for a
// parameter so large that it takes thousands of terms.
func gammaFractionFloat(a, x float64) float64 {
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
	return h
}

// GammaDensity is the density of the gamma distribution with shape a and
// scale 1 at x > 0.
func GammaDensity(a float64, x DD) DD {
	return Exp(Log(x).Mul(Sum(a, -1)).Sub(x).Sub(Lgamma(D(a))))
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

// solve returns the least x in (0, max] for which reached is true, given
// that it is true from some point on. It halves the interval between two
// neighbouring floating-point representations, which takes at most 63 steps.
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
