package calc

import (
	"math"

	"recursiveai.org/go/onedocument/internal/special"
)

// Probability distributions. The special functions are in internal/special.

// dist makes a distribution under each of its names. Every argument is a
// number, and logical values count as numbers, except the one at index flag
// (none when negative), which is a logical value: TRUE for the distribution
// function and FALSE for the density.
func dist(names []string, min, max, flag int, eval func(x []float64) Value) []Function {
	list := make([]Function, len(names))
	for i, name := range names {
		list[i] = Function{Name: name, MinArgs: min, MaxArgs: max, HandlesErrors: true, Eval: func(c *Call, args []Value) Value {
			var buf [8]float64
			x := buf[:len(args)]
			for k, a := range args {
				if k == flag {
					b, code := ToBool(a)
					if code != 0 {
						return ErrorValue(code)
					}
					if b {
						x[k] = 1
					}
					continue
				}
				f, code := c.Number(a)
				if code != 0 {
					return ErrorValue(code)
				}
				x[k] = f
			}
			return eval(x)
		}}
	}
	return list
}

// either picks the distribution function or the density.
func either(cumulative float64, cdf, pdf func() float64) Value {
	if cumulative != 0 {
		return NumberValue(cdf())
	}
	return NumberValue(pdf())
}

func normal(x []float64) Value {
	if x[2] <= 0 {
		return numError
	}
	z := special.Sum(x[0], -x[1]).Over(x[2])
	return either(x[3], func() float64 { return special.NormalCDFOf(z).Hi }, func() float64 { return special.NormalDensityOf(z).Over(x[2]).Hi })
}

func normalInv(x []float64) Value {
	p, mean, sd := x[0], arg(x, 1, 0), arg(x, 2, 1)
	if p <= 0 || p >= 1 || sd <= 0 {
		return numError
	}
	return NumberValue(mean + float64(sd*special.NormalInv(p)))
}

// lognormal is the distribution function or density of the exponential of a
// normal variable.
func lognormal(x []float64) Value {
	if x[0] <= 0 || x[2] <= 0 {
		return numError
	}
	z := special.Log(special.D(x[0])).Plus(-x[1]).Over(x[2])
	return either(arg(x, 3, 1), func() float64 { return special.NormalCDFOf(z).Hi }, func() float64 {
		return special.NormalDensityOf(z).Div(special.Prod(x[0], x[2])).Hi
	})
}

func lognormalInv(x []float64) Value {
	if x[0] <= 0 || x[0] >= 1 || x[2] <= 0 {
		return numError
	}
	return NumberValue(math.Exp(x[1] + float64(x[2]*special.NormalInv(x[0]))))
}

// margin is half the width of a confidence interval.
func margin(alpha, sd, n float64, t bool) Value {
	n = math.Trunc(n)
	switch {
	case alpha <= 0 || alpha >= 1 || sd <= 0 || n < 1:
		return numError
	case t && n == 1:
		return ErrorValue(ErrorDiv0)
	}
	var q float64
	if t {
		q = special.TTailsInv(alpha, n-1)
	} else {
		q = -special.NormalInv(alpha / 2)
	}
	return NumberValue(float64(q*sd) / math.Sqrt(n))
}

func gammaDist(x []float64) Value {
	v, a, b := x[0], x[1], x[2]
	if v < 0 || a <= 0 || b <= 0 {
		return numError
	}
	w := special.D(v).Over(b)
	return either(x[3], func() float64 { return special.GammaPOf(a, w) }, func() float64 {
		switch {
		case v > 0:
			return special.GammaDensity(a, w).Over(b).Hi
		case a == 1:
			return 1 / b
		case a < 1:
			return math.Inf(1)
		}
		return 0
	})
}

func gammaInv(x []float64) Value {
	p, a, b := x[0], x[1], x[2]
	if p < 0 || p >= 1 || a <= 0 || b <= 0 {
		return numError
	}
	return NumberValue(float64(b * special.GammaPInv(a, p)))
}

func exponential(x []float64) Value {
	v, l := x[0], x[1]
	if v < 0 || l <= 0 {
		return numError
	}
	return either(x[2], func() float64 { return -math.Expm1(float64(-l * v)) }, func() float64 { return float64(l * math.Exp(float64(-l*v))) })
}

func weibull(x []float64) Value {
	v, a, b := x[0], x[1], x[2]
	if v < 0 || a <= 0 || b <= 0 {
		return numError
	}
	var w, power special.DD
	if v > 0 {
		w = special.D(v).Over(b)
		power = special.Pow(w, a)
	}
	return either(x[3], func() float64 { return -special.Expm1(power.Neg()).Hi }, func() float64 {
		// Excel gives 0 at 0 for every shape.
		if v == 0 {
			return 0
		}
		e := special.Exp(special.Log(w).Mul(special.Sum(a, -1)).Sub(power))
		if e.Hi == 0 {
			return 0
		}
		return special.D(a).Over(b).Mul(e).Hi
	})
}

// freedom reports whether degrees of freedom are in Excel's range.
func freedom(df float64) bool { return df >= 1 && df <= 1e10 }

func chiSquare(x []float64) Value {
	v, df := x[0], math.Trunc(x[1])
	if v < 0 || !freedom(df) {
		return numError
	}
	return either(x[2], func() float64 { return special.GammaP(df/2, v/2) }, func() float64 {
		switch {
		case v > 0:
			return special.GammaDensity(df/2, special.D(v/2)).Hi / 2
		case df == 2:
			return 0.5
		case df < 2:
			return math.Inf(1)
		}
		return 0
	})
}

func chiSquareRight(x []float64) Value {
	v, df := x[0], math.Trunc(x[1])
	if v < 0 || !freedom(df) {
		return numError
	}
	return NumberValue(special.GammaQ(df/2, v/2))
}

func chiSquareInv(x []float64) Value {
	p, df := x[0], math.Trunc(x[1])
	if p < 0 || p >= 1 || !freedom(df) {
		return numError
	}
	return NumberValue(2 * special.GammaPInv(df/2, p))
}

func chiSquareRightInv(x []float64) Value {
	p, df := x[0], math.Trunc(x[1])
	if p <= 0 || p > 1 || !(df >= 1) {
		return numError
	}
	// Excel does not apply the limit on the degrees of freedom here. Past it
	// the quantile is its Cornish-Fisher expansion (Abramowitz and Stegun
	// 26.4.17 and 26.2.49), whose further terms are below the last bit.
	if df > 1e10 {
		if p == 1 {
			return NumberValue(0)
		}
		z := -special.NormalInv(p)
		s := math.Sqrt(2 * df)
		return NumberValue(df + (float64(z*s) + float64(2.0/3*(float64(z*z)-1)) + float64(z*(float64(z*z)-7))/(9*s)))
	}
	return NumberValue(2 * special.GammaQInv(df/2, p))
}

func studentLeft(x []float64) Value {
	t, df := x[0], math.Trunc(x[1])
	// The density has no upper limit to the degrees of freedom. Below 1 it is
	// an error whose kind follows from the parts of the formula.
	if x[2] == 0 && df < 1 && (df == 0 || t != 0 && t*t <= -df) {
		return ErrorValue(ErrorDiv0)
	}
	if df < 1 || x[2] != 0 && df > 1e10 {
		return numError
	}
	return either(x[2], func() float64 { return special.TCDF(t, df) }, func() float64 { return special.TDensity(t, df) })
}

func studentRight(x []float64) Value {
	df := math.Trunc(x[1])
	if !freedom(df) {
		return numError
	}
	return NumberValue(special.TCDF(-x[0], df))
}

func studentTwo(x []float64) Value {
	df := math.Trunc(x[1])
	if x[0] < 0 || !freedom(df) {
		return numError
	}
	return NumberValue(special.TTails(x[0], df))
}

// tdist is the compatibility form, with one or two tails.
func tdist(x []float64) Value {
	df, tails := math.Trunc(x[1]), math.Trunc(x[2])
	if x[0] < 0 || !freedom(df) || (tails != 1 && tails != 2) {
		return numError
	}
	return NumberValue(special.TTails(x[0], df) * tails / 2)
}

func studentInv(x []float64) Value {
	p, df := x[0], math.Trunc(x[1])
	if p == 0 && df == 1 {
		return ErrorValue(ErrorDiv0)
	}
	if p <= 0 || p >= 1 || !freedom(df) {
		return numError
	}
	t := special.TTailsInv(2*min(p, 1-p), df)
	if p < 0.5 {
		t = -t
	}
	return NumberValue(t)
}

func studentTwoInv(x []float64) Value {
	p, df := x[0], math.Trunc(x[1])
	switch {
	case !freedom(df) || p < 0 || p >= 2:
		return numError
	case p == 0:
		if df == 1 {
			return ErrorValue(ErrorDiv0)
		}
		return numError
	case p > 1:
		// Excel goes on past the documented limit with the negative values.
		return NumberValue(-special.TTailsInv(2-p, df))
	}
	return NumberValue(special.TTailsInv(p, df))
}

func fisherF(x []float64) Value {
	v, a, b := x[0], math.Trunc(x[1]), math.Trunc(x[2])
	if v < 0 || !freedom(a) || !freedom(b) {
		return numError
	}
	return either(x[3], func() float64 { l, _ := special.FCDF(special.D(v), a, b); return l }, func() float64 {
		switch {
		case v > 0:
			return special.FDensity(v, a, b)
		case a == 2:
			return 1
		case a < 2:
			return math.Inf(1)
		}
		return 0
	})
}

func fisherRight(x []float64) Value {
	v, a, b := x[0], math.Trunc(x[1]), math.Trunc(x[2])
	if v < 0 || !freedom(a) || !freedom(b) {
		return numError
	}
	_, upper := special.FCDF(special.D(v), a, b)
	return NumberValue(upper)
}

func fisherInv(x []float64) Value {
	p, a, b := x[0], math.Trunc(x[1]), math.Trunc(x[2])
	if p < 0 || p >= 1 || !freedom(a) || !freedom(b) {
		return numError
	}
	return NumberValue(special.FLowerInv(p, a, b))
}

func fisherRightInv(x []float64) Value {
	p, a, b := x[0], math.Trunc(x[1]), math.Trunc(x[2])
	if p <= 0 || p > 1 || !freedom(a) || !freedom(b) {
		return numError
	}
	return NumberValue(special.FUpperInv(p, a, b))
}

// beta evaluates the beta distribution on the interval from lo to hi.
func beta(v, a, b, lo, hi, cumulative float64) Value {
	if a <= 0 || b <= 0 || v < lo || v > hi || lo == hi {
		return numError
	}
	width := special.Sum(hi, -lo)
	z, rest := special.Sum(v, -lo).Div(width), special.Sum(hi, -v).Div(width)
	// At the ends Excel gives 0 for the density, even where it is infinite,
	// except for some small parameters.
	if cumulative == 0 && (z.Hi == 0 && a <= 1 && b <= 1 || rest.Hi == 0 && b <= 1) {
		return numError
	}
	return either(cumulative, func() float64 {
		i, _ := special.BetaBoth(a, b, z, rest)
		return i.Hi
	}, func() float64 {
		if z.Hi == 0 || rest.Hi == 0 {
			return 0
		}
		return special.BetaDensity(a, b, z, rest).Div(width).Hi
	})
}

func betaInv(x []float64) Value {
	p, a, b, lo, hi := x[0], x[1], x[2], arg(x, 3, 0), arg(x, 4, 1)
	if p <= 0 || p >= 1 || a <= 0 || b <= 0 || hi <= lo {
		return numError
	}
	return NumberValue(lo + float64((hi-lo)*special.BetaInv(a, b, p)))
}

func binomial(x []float64) Value {
	k, n, p := math.Trunc(x[0]), math.Trunc(x[1]), x[2]
	if k < 0 || k > n || p < 0 || p > 1 {
		return numError
	}
	// Excel refuses this one density.
	if x[3] == 0 && p == 1 && k == 0 && n > 0 {
		return numError
	}
	return either(x[3], func() float64 { return special.BinomialCDF(k, n, p) }, func() float64 { return special.Binomial(k, n, p).Hi })
}

func binomialRange(c *Call, x []float64) Value {
	n, p, from := math.Trunc(x[0]), x[1], math.Trunc(x[2])
	to := math.Trunc(arg(x, 3, x[2]))
	if n < 0 || p < 0 || p > 1 || from < 0 || from > n || to < from || to > n {
		return numError
	}
	if to == from {
		return NumberValue(special.Binomial(from, n, p).Hi)
	}
	if to-from < 1000 {
		var s special.DD
		for k := from; k <= to; k++ {
			c.Step(1)
			s = s.Add(special.Binomial(k, n, p))
		}
		return NumberValue(s.Hi)
	}
	return NumberValue(special.BinomialCDF(to, n, p) - special.BinomialCDF(from-1, n, p))
}

func binomialInv(x []float64) Value {
	n, p, alpha := math.Trunc(x[0]), x[1], x[2]
	if n < 0 || n > 1e15 || p <= 0 || p >= 1 || alpha <= 0 || alpha >= 1 {
		return numError
	}
	lo, hi := -1.0, n
	for hi-lo > 1 {
		mid := math.Floor((lo + hi) / 2)
		// Where the probability equals the criterion, Excel's own sum falls
		// just short of it, so a tie within rounding does not reach it.
		if special.BinomialCDF(mid, n, p) > alpha*(1+0x1p-50) {
			hi = mid
		} else {
			lo = mid
		}
	}
	return NumberValue(hi)
}

func negativeBinomial(x []float64) Value {
	f, s, p := math.Trunc(x[0]), math.Trunc(x[1]), x[2]
	if f < 0 || s < 1 || p <= 0 || p >= 1 {
		return numError
	}
	return either(arg(x, 3, 0), func() float64 { return special.BetaI(s, f+1, p) }, func() float64 {
		return special.NegativeBinomial(f, s, p)
	})
}

func poisson(x []float64) Value {
	k, m := math.Trunc(x[0]), x[1]
	// Excel answers the cumulative chance of no event for any mean.
	if k == 0 && x[2] != 0 {
		return NumberValue(math.Exp(-m))
	}
	if k < 0 || m < 0 {
		return numError
	}
	if m == 0 {
		return either(x[2], func() float64 { return 1 }, func() float64 {
			if k == 0 {
				return 1
			}
			return 0
		})
	}
	return either(x[2], func() float64 { return special.PoissonCDF(k, m) }, func() float64 { return special.Poisson(k, m) })
}

// hypergeometric is the chance of k successes in a sample of n from a
// population of size with the given number of successes. The density is
// written with binomial densities of one common probability, which cancels.
func (c *Call) hypergeometric(x []float64, cumulative bool) Value {
	k, n, successes, size := math.Trunc(x[0]), math.Trunc(x[1]), math.Trunc(x[2]), math.Trunc(x[3])
	if size < 0 || n < 0 || n > size || successes < 0 || successes > size || k < 0 {
		return numError
	}
	lowest, highest := max(0, n-(size-successes)), min(n, successes)
	density := func(k float64) special.DD {
		switch {
		case k < lowest || k > highest:
			return special.D(0)
		case n == 0 || n == size:
			return special.D(1)
		}
		return special.Hypergeometric(k, n, successes, size)
	}
	if !cumulative {
		return NumberValue(density(k).Hi)
	}
	var s special.DD
	for i := lowest; i <= min(k, highest); i++ {
		// A term is three binomial coefficients, several times the work of a
		// term of the other sums.
		c.Step(5 * costlyStep)
		s = s.Add(density(i))
	}
	return NumberValue(min(s.Hi, 1))
}

func init() {
	add := func(list []Function) { register(list...) }
	names := func(n ...string) []string { return n }

	add(dist(names("NORM.DIST", "NORMDIST"), 4, 4, 3, normal))
	add(dist(names("NORM.S.DIST"), 2, 2, 1, func(x []float64) Value { return normal([]float64{x[0], 0, 1, x[1]}) }))
	add(dist(names("NORMSDIST"), 1, 1, -1, func(x []float64) Value { return NumberValue(special.NormalCDF(x[0])) }))
	add(dist(names("NORM.INV", "NORMINV"), 3, 3, -1, normalInv))
	add(dist(names("NORM.S.INV", "NORMSINV"), 1, 1, -1, normalInv))
	add(dist(names("PHI"), 1, 1, -1, func(x []float64) Value { return NumberValue(special.NormalDensity(x[0])) }))
	add(dist(names("GAUSS"), 1, 1, -1, func(x []float64) Value { return NumberValue(math.Erf(x[0]/math.Sqrt2) / 2) }))
	add(dist(names("FISHER"), 1, 1, -1, func(x []float64) Value {
		if math.Abs(x[0]) >= 1 {
			return numError
		}
		return NumberValue(math.Atanh(x[0]))
	}))
	add(dist(names("FISHERINV"), 1, 1, -1, func(x []float64) Value { return NumberValue(math.Tanh(x[0])) }))

	add(dist(names("LOGNORM.DIST"), 4, 4, 3, lognormal))
	add(dist(names("LOGNORMDIST"), 3, 3, -1, lognormal))
	add(dist(names("LOGNORM.INV", "LOGINV"), 3, 3, -1, lognormalInv))
	add(dist(names("CONFIDENCE", "CONFIDENCE.NORM"), 3, 3, -1, func(x []float64) Value { return margin(x[0], x[1], x[2], false) }))
	add(dist(names("CONFIDENCE.T"), 3, 3, -1, func(x []float64) Value { return margin(x[0], x[1], x[2], true) }))

	add(dist(names("GAMMALN", "GAMMALN.PRECISE"), 1, 1, -1, func(x []float64) Value {
		if x[0] <= 0 {
			return numError
		}
		g, _ := math.Lgamma(x[0])
		return NumberValue(g)
	}))
	add(dist(names("GAMMA"), 1, 1, -1, func(x []float64) Value {
		if x[0] <= 0 && x[0] == math.Trunc(x[0]) {
			return numError
		}
		return NumberValue(math.Gamma(x[0]))
	}))
	add(dist(names("GAMMA.DIST", "GAMMADIST"), 4, 4, 3, gammaDist))
	add(dist(names("GAMMA.INV", "GAMMAINV"), 3, 3, -1, gammaInv))
	add(dist(names("EXPON.DIST", "EXPONDIST"), 3, 3, 2, exponential))
	add(dist(names("WEIBULL.DIST", "WEIBULL"), 4, 4, 3, weibull))

	add(dist(names("CHISQ.DIST"), 3, 3, 2, chiSquare))
	add(dist(names("CHISQ.DIST.RT", "CHIDIST"), 2, 2, -1, chiSquareRight))
	add(dist(names("CHISQ.INV"), 2, 2, -1, chiSquareInv))
	add(dist(names("CHISQ.INV.RT", "CHIINV"), 2, 2, -1, chiSquareRightInv))

	add(dist(names("T.DIST"), 3, 3, 2, studentLeft))
	add(dist(names("T.DIST.RT"), 2, 2, -1, studentRight))
	add(dist(names("T.DIST.2T"), 2, 2, -1, studentTwo))
	add(dist(names("TDIST"), 3, 3, -1, tdist))
	add(dist(names("T.INV"), 2, 2, -1, studentInv))
	add(dist(names("T.INV.2T", "TINV"), 2, 2, -1, studentTwoInv))

	add(dist(names("F.DIST"), 4, 4, 3, fisherF))
	add(dist(names("F.DIST.RT", "FDIST"), 3, 3, -1, fisherRight))
	add(dist(names("F.INV"), 3, 3, -1, fisherInv))
	add(dist(names("F.INV.RT", "FINV"), 3, 3, -1, fisherRightInv))

	add(dist(names("BETA.DIST"), 4, 6, 3, func(x []float64) Value { return beta(x[0], x[1], x[2], arg(x, 4, 0), arg(x, 5, 1), x[3]) }))
	add(dist(names("BETADIST"), 3, 5, -1, func(x []float64) Value { return beta(x[0], x[1], x[2], arg(x, 3, 0), arg(x, 4, 1), 1) }))
	add(dist(names("BETA.INV", "BETAINV"), 3, 5, -1, betaInv))

	add(dist(names("BINOM.DIST", "BINOMDIST"), 4, 4, 3, binomial))
	add(dist(names("BINOM.INV", "CRITBINOM"), 3, 3, -1, binomialInv))
	add(dist(names("NEGBINOM.DIST"), 4, 4, 3, negativeBinomial))
	add(dist(names("NEGBINOMDIST"), 3, 3, -1, negativeBinomial))
	add(dist(names("POISSON.DIST", "POISSON"), 3, 3, 2, poisson))
	ranged := numeric("BINOM.DIST.RANGE", 3, 4, nil)
	ranged.Eval = withCall(binomialRange)
	register(ranged)
	for name, args := range map[string]int{"HYPGEOMDIST": 4, "HYPGEOM.DIST": 5} {
		f := numeric(name, args, args, nil)
		f.HandlesErrors = true
		f.Eval = func(c *Call, a []Value) Value {
			cumulative := false
			if len(a) == 5 {
				var code ErrorCode
				if cumulative, code = ToBool(a[4]); code != 0 {
					return ErrorValue(code)
				}
			}
			return withCall(func(c *Call, x []float64) Value { return c.hypergeometric(x, cumulative) })(c, a[:4])
		}
		register(f)
	}
}

// withCall is numeric's evaluation for a function that needs the call.
func withCall(eval func(c *Call, x []float64) Value) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		x := make([]float64, len(args))
		for i, a := range args {
			f, code := c.Number(a)
			if code != 0 {
				return ErrorValue(code)
			}
			x[i] = f
		}
		return eval(c, x)
	}
}
