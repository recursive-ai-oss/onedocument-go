package special

import "math"

// BesselI is the modified Bessel function of the first kind of whole order
// n >= 0, by the series DLMF 10.25.2, whose terms all have one sign. step is
// called once for every term and recurrence.
func BesselI(x float64, n int, step func()) float64 {
	half := math.Abs(x) / 2
	if half == 0 {
		return indicator(n == 0)
	}
	// The first term is half^n / n!.
	g, _ := math.Lgamma(float64(n) + 1)
	term := math.Exp(float64(float64(n)*math.Log(half)) - g)
	if term == 0 && half < float64(n) {
		return 0
	}
	sum := term
	q := float64(half * half)
	for k := 1; k < maxTerms; k++ {
		step()
		term = float64(term * (q / (float64(k) * float64(k+n))))
		sum += term
		if term <= sum*epsilon || math.IsInf(sum, 0) {
			break
		}
	}
	if x < 0 && n%2 == 1 {
		return -sum
	}
	return sum
}

// BesselK is the modified Bessel function of the second kind of whole order
// n >= 0 at x > 0. K0 and K1 come from the integral DLMF 10.32.9, on which the
// trapezoidal rule converges exponentially, and higher orders from the upward
// recurrence DLMF 10.29.1. It returns +Inf when the value overflows.
func BesselK(x float64, n int, step func()) float64 {
	k0, k1 := besselK01(x, step)
	if n == 0 {
		return k0
	}
	for i := 1; i < n; i++ {
		step()
		k0, k1 = k1, k0+float64(float64(2*i)/x*k1)
		if math.IsInf(k1, 0) {
			break
		}
	}
	return k1
}

func besselK01(x float64, step func()) (k0, k1 float64) {
	// The integrand is exp(-x cosh t) times 1 or cosh t; exp(-x) is taken
	// out of the sum.
	h := 0.05
	if x > 50 {
		h = 0.4 / math.Sqrt(x)
	}
	k0, k1 = 0.5, 0.5
	for i := 1; i < maxTerms; i++ {
		step()
		t := float64(float64(i) * h)
		s := math.Sinh(t / 2)
		e := math.Exp(float64(-2*x*s) * s) // exp(-x (cosh t - 1))
		c := math.Cosh(t)
		k0 += e
		k1 += float64(e * c)
		if float64(e*c) <= k1*epsilon {
			break
		}
	}
	scale := float64(math.Exp(-x) * h)
	return float64(k0 * scale), float64(k1 * scale)
}
