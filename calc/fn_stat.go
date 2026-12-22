package calc

import (
	"cmp"
	"math"
	"slices"
)

// Descriptive statistics.

// collect returns the numbers of a list of arguments, read as SUM reads them.
func (c *Call) collect(args []Value) ([]float64, ErrorCode) {
	var x []float64
	code := c.Numbers(args, func(f float64) { x = append(x, f) })
	return x, code
}

// collectAll returns the values of a list of arguments as AVERAGEA and its
// relatives read them: in references text counts as 0 and logical values as 0
// or 1. In arrays logical values are skipped, and text counts as 0 only when
// arrayText is set, as for AVERAGEA.
func (c *Call) collectAll(args []Value, arrayText bool) ([]float64, ErrorCode) {
	var x []float64
	if code := c.singles(args); code != 0 {
		return nil, code
	}
	var failed ErrorCode
	for _, a := range args {
		if a.kind != KindReference && a.kind != KindArray {
			f, code := c.Number(a)
			if code != 0 {
				return nil, code
			}
			x = append(x, f)
			continue
		}
		c.Each(a, func(v Value) bool {
			switch v.kind {
			case KindNumber:
				x = append(x, v.num)
			case KindBool:
				if a.kind == KindReference {
					x = append(x, v.num)
				}
			case KindText:
				if a.kind == KindReference || arrayText {
					x = append(x, 0)
				}
			case KindError:
				failed = v.code
			}
			return failed == 0
		})
		if failed != 0 {
			return nil, failed
		}
	}
	return x, 0
}

func sumOf(x []float64) float64 {
	s := 0.0
	for _, v := range x {
		s += v
	}
	return s
}

func meanOf(x []float64) float64 { return sumOf(x) / float64(len(x)) }

// moments returns the mean and the sum of the squared deviations from it, the
// second corrected for the rounding of the first.
func moments(x []float64) (mean, squares float64) {
	mean = meanOf(x)
	rest := 0.0
	for _, v := range x {
		d := v - mean
		squares += float64(d * d)
		rest += d
	}
	squares -= float64(rest*rest) / float64(len(x))
	return mean, max(squares, 0)
}

// variance divides the squared deviations of at least 1+lost numbers by their
// count less lost.
func variance(x []float64, lost int) Value {
	if len(x) <= lost {
		return ErrorValue(ErrorDiv0)
	}
	_, squares := moments(x)
	return NumberValue(squares / float64(len(x)-lost))
}

func deviation(x []float64, lost int) Value {
	v := variance(x, lost)
	if v.kind == KindNumber {
		v.num = math.Sqrt(v.num)
	}
	return v
}

func averageOf(x []float64) Value {
	if len(x) == 0 {
		return ErrorValue(ErrorDiv0)
	}
	return NumberValue(meanOf(x))
}

func maxOf(x []float64) Value {
	if len(x) == 0 {
		return NumberValue(0)
	}
	return NumberValue(slices.Max(x))
}

func minOf(x []float64) Value {
	if len(x) == 0 {
		return NumberValue(0)
	}
	return NumberValue(slices.Min(x))
}

// median sorts x.
func median(x []float64) Value {
	n := len(x)
	if n == 0 {
		return numError
	}
	slices.Sort(x)
	if n%2 == 1 {
		return NumberValue(x[n/2])
	}
	return NumberValue(x[n/2-1]/2 + x[n/2]/2)
}

// modes returns the numbers that occur most often, more than once, in the
// order of their first occurrence.
func modes(x []float64) []float64 {
	count := make(map[float64]int, len(x))
	best := 1
	for _, v := range x {
		count[v]++
		best = max(best, count[v])
	}
	var out []float64
	if best < 2 {
		return nil
	}
	for _, v := range x {
		if count[v] == best {
			out = append(out, v)
			count[v] = 0
		}
	}
	return out
}

func mode(x []float64) Value {
	m := modes(x)
	if len(m) == 0 {
		return ErrorValue(ErrorNA)
	}
	return NumberValue(m[0])
}

// percentile interpolates in the sorted x at k of the way. The exclusive form
// places the values at 1/(n+1) to n/(n+1).
func percentile(x []float64, k float64, exclusive bool) Value {
	n := len(x)
	if n == 0 || k < 0 || k > 1 {
		return numError
	}
	at := float64(k * float64(n-1))
	if exclusive {
		at = float64(k*float64(n+1)) - 1
		if at < -1e-9 || at > float64(n-1)+1e-9 {
			return numError
		}
		at = max(0, min(at, float64(n-1)))
	}
	i := int(at)
	if i >= n-1 {
		return NumberValue(x[n-1])
	}
	f := at - float64(i)
	return NumberValue(x[i] + float64(f*(x[i+1]-x[i])))
}

func quartile(x []float64, q float64, exclusive bool) Value {
	q = math.Trunc(q)
	if q < 0 || q > 4 || (exclusive && (q == 0 || q == 4)) {
		return numError
	}
	return percentile(x, q/4, exclusive)
}

func kth(x []float64, k float64, largest bool) Value {
	if k < 1 || k > float64(len(x)) {
		return numError
	}
	// Excel takes a fraction down for SMALL and up for LARGE.
	if largest {
		k = math.Ceil(k)
	}
	if largest {
		return NumberValue(x[len(x)-int(k)])
	}
	return NumberValue(x[int(k)-1])
}

// overNumbers makes a function of all the numbers of its arguments.
func overNumbers(name string, eval func(x []float64) Value) Function {
	return Function{Name: name, MinArgs: 1, MaxArgs: 255, Params: []ArgKind{ArgAny}, Eval: func(c *Call, args []Value) Value {
		x, code := c.collect(args)
		if code != 0 {
			return ErrorValue(code)
		}
		return eval(x)
	}}
}

func overValues(name string, eval func(x []float64) Value) Function {
	return Function{Name: name, MinArgs: 1, MaxArgs: 255, Params: []ArgKind{ArgAny}, Eval: func(c *Call, args []Value) Value {
		x, code := c.collectAll(args, name == "AVERAGEA")
		if code != 0 {
			return ErrorValue(code)
		}
		return eval(x)
	}}
}

// ofData makes a function of a data set and one number, which may be an array
// of numbers. The data reaches eval sorted.
func ofData(name string, eval func(x []float64, k float64) Value) Function {
	return Function{Name: name, MinArgs: 2, MaxArgs: 2, Params: []ArgKind{ArgAny, ArgScalar}, Eval: func(c *Call, args []Value) Value {
		// A number that is none is reported before an error in the data.
		if args[1].kind == KindText {
			if _, code := c.Number(args[1]); code != 0 {
				return ErrorValue(code)
			}
		}
		x, code := c.collect(args[:1])
		if code != 0 {
			return ErrorValue(code)
		}
		slices.Sort(x)
		c.Step(len(x))
		return c.Lift(func(a []Value) Value {
			k, code := c.Number(a[0])
			if code != 0 {
				return ErrorValue(code)
			}
			return eval(x, k)
		}, args[1])
	}}
}

// geometric and harmonic means need positive numbers.
func positiveMean(f, back func(float64) float64) func([]float64) Value {
	return func(x []float64) Value {
		if len(x) == 0 {
			return numError
		}
		s := 0.0
		for _, v := range x {
			if v <= 0 {
				return numError
			}
			s += f(v)
		}
		return NumberValue(back(s / float64(len(x))))
	}
}

func reciprocalOf(x float64) float64 { return 1 / x }

func devsq(x []float64) Value {
	if len(x) == 0 {
		return numError
	}
	_, s := moments(x)
	return NumberValue(s)
}

func avedev(x []float64) Value {
	if len(x) == 0 {
		return numError
	}
	m, s := meanOf(x), 0.0
	for _, v := range x {
		s += math.Abs(v - m)
	}
	return NumberValue(s / float64(len(x)))
}

// standardMoment is the sum of the k-th powers of the deviations, each in
// units of sd.
func standardMoment(x []float64, mean, sd float64, k int) float64 {
	s := 0.0
	for _, v := range x {
		z := (v - mean) / sd
		p := z
		for range k - 1 {
			p = float64(p * z)
		}
		s += p
	}
	return s
}

func skew(population bool) func([]float64) Value {
	return func(x []float64) Value {
		n := float64(len(x))
		if len(x) < 3 {
			return ErrorValue(ErrorDiv0)
		}
		mean, squares := moments(x)
		if squares == 0 {
			return ErrorValue(ErrorDiv0)
		}
		if population {
			return NumberValue(standardMoment(x, mean, math.Sqrt(squares/n), 3) / n)
		}
		return NumberValue(n / float64((n-1)*(n-2)) * standardMoment(x, mean, math.Sqrt(squares/(n-1)), 3))
	}
}

func kurt(x []float64) Value {
	n := float64(len(x))
	if len(x) < 4 {
		return ErrorValue(ErrorDiv0)
	}
	mean, squares := moments(x)
	if squares == 0 {
		return ErrorValue(ErrorDiv0)
	}
	s := standardMoment(x, mean, math.Sqrt(squares/(n-1)), 4)
	a := float64(n*(n+1)) / float64((n-1)*(n-2)*(n-3))
	b := float64(3*(n-1)*(n-1)) / float64((n-2)*(n-3))
	return NumberValue(float64(a*s) - b)
}

func trimmean(x []float64, p float64) Value {
	if p < 0 || p >= 1 || len(x) == 0 {
		return numError
	}
	cut := int(float64(len(x))*p) / 2
	return NumberValue(meanOf(x[cut : len(x)-cut]))
}

// percentRank is the inverse of percentile, cut to the given significance.
func percentRank(exclusive bool) Function {
	return Function{Name: map[bool]string{false: "PERCENTRANK.INC", true: "PERCENTRANK.EXC"}[exclusive], MinArgs: 2, MaxArgs: 3, Params: []ArgKind{ArgAny, ArgScalar}, Eval: func(c *Call, args []Value) Value {
		if args[1].kind == KindText {
			if _, code := c.Number(args[1]); code != 0 {
				return ErrorValue(code)
			}
		}
		x, code := c.collect(args[:1])
		if code != 0 {
			return ErrorValue(code)
		}
		slices.Sort(x)
		c.Step(len(x))
		rest := []Value{args[1], NumberValue(3)}
		if len(args) > 2 && !args[2].missing {
			rest[1] = args[2]
		}
		return c.Lift(func(a []Value) Value {
			v, code := c.Number(a[0])
			if code != 0 {
				return ErrorValue(code)
			}
			digits, code := c.Number(a[1])
			if code != 0 {
				return ErrorValue(code)
			}
			digits = math.Trunc(digits)
			if len(x) == 0 {
				return ErrorValue(ErrorNA)
			}
			if digits < 1 {
				return numError
			}
			i, found := slices.BinarySearch(x, v)
			if (i == 0 && !found) || i == len(x) {
				return ErrorValue(ErrorNA)
			}
			at := float64(i)
			if !found {
				at = float64(i-1) + (v-x[i-1])/(x[i]-x[i-1])
			}
			var r float64
			switch {
			case exclusive:
				r = (at + 1) / float64(len(x)+1)
			case len(x) == 1:
				r = 1
			default:
				r = at / float64(len(x)-1)
			}
			return NumberValue(roundDigits(r, places(digits), roundDown))
		}, rest...)
	}}
}

// ranking is the place of a number among those of a reference.
func ranking(name string, average bool) Function {
	return Function{Name: name, MinArgs: 2, MaxArgs: 3, Params: []ArgKind{ArgScalar, ArgAny, ArgScalar}, HandlesErrors: true, Eval: func(c *Call, args []Value) Value {
		if args[0].kind == KindError {
			return args[0]
		}
		v, code := c.Number(args[0])
		if code != 0 {
			return ErrorValue(code)
		}
		ascending := false
		if len(args) > 2 && !args[2].missing {
			if ascending, code = ToBool(args[2]); code != 0 {
				return ErrorValue(code)
			}
		}
		if args[1].kind == KindError {
			return args[1]
		}
		if args[1].kind != KindReference {
			return ErrorValue(ErrorValueError)
		}
		before, same := 0, 0
		c.Each(args[1], func(x Value) bool {
			switch {
			case x.kind != KindNumber:
			case x.num == v:
				same++
			case (x.num < v) == ascending:
				before++
			}
			return true
		})
		if same == 0 {
			return ErrorValue(ErrorNA)
		}
		if average {
			return NumberValue(float64(before) + float64(same+1)/2)
		}
		return NumberValue(float64(before + 1))
	}}
}

// frequency counts the data that falls into each interval the bins bound.
func frequency(c *Call, args []Value) Value {
	data, code := c.collect(args[:1])
	if code != 0 {
		return ErrorValue(code)
	}
	bins, code := c.collect(args[1:])
	if code == ErrorValueError && args[1].kind == KindText {
		// Excel takes a single bin that is no number as 0.
		bins, code = []float64{0}, 0
	}
	if code != 0 {
		return ErrorValue(code)
	}
	order := make([]int, len(bins))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int { return cmp.Compare(bins[i], bins[j]) })
	slices.Sort(data)
	c.Step(len(data) + len(bins))
	out := c.NewArray(len(bins)+1, 1)
	done := 0
	for _, i := range order {
		n, _ := slices.BinarySearch(data, math.Nextafter(bins[i], math.Inf(1)))
		n = max(n, done)
		out.data[i] = NumberValue(float64(n - done))
		done = n
	}
	out.data[len(bins)] = NumberValue(float64(len(data) - done))
	return ArrayValue(out)
}

// prob adds the probabilities of the values between two limits.
func prob(c *Call, args []Value) Value {
	x, p := asArray(args[0]), asArray(args[1])
	lo, code := c.Number(c.operand(args[2]))
	if code != 0 {
		return ErrorValue(code)
	}
	hi := lo
	if len(args) > 3 && !args[3].missing {
		if hi, code = c.Number(c.operand(args[3])); code != 0 {
			return ErrorValue(code)
		}
	}
	if len(x.data) != len(p.data) {
		return ErrorValue(ErrorNA)
	}
	c.Step(len(x.data))
	total, sum := 0.0, 0.0
	for i, v := range p.data {
		w := x.data[i]
		if v.kind == KindError {
			return v
		}
		if w.kind == KindError {
			return w
		}
		if v.kind != KindNumber || w.kind != KindNumber {
			continue
		}
		if v.num <= 0 || v.num > 1 {
			return numError
		}
		sum += v.num
		if w.num >= lo && w.num <= hi {
			total += v.num
		}
	}
	if math.Abs(sum-1) > 1e-7 {
		return numError
	}
	return NumberValue(total)
}

func standardize(x []float64) Value {
	if x[2] <= 0 {
		return numError
	}
	return NumberValue((x[0] - x[1]) / x[2])
}

func init() {
	stdev := func(x []float64) Value { return deviation(x, 1) }
	stdevp := func(x []float64) Value { return deviation(x, 0) }
	vars := func(x []float64) Value { return variance(x, 1) }
	varp := func(x []float64) Value { return variance(x, 0) }
	modeMult := overNumbers("MODE.MULT", nil)
	modeMult.Eval = func(c *Call, args []Value) Value {
		x, code := c.collect(args)
		if code != 0 {
			return ErrorValue(code)
		}
		m := modes(x)
		if len(m) == 0 {
			return ErrorValue(ErrorNA)
		}
		out := c.NewArray(len(m), 1)
		for i, v := range m {
			out.data[i] = NumberValue(v)
		}
		return ArrayValue(out)
	}
	register(
		overValues("AVERAGEA", averageOf),
		overValues("MAXA", maxOf),
		overValues("MINA", minOf),
		overNumbers("MEDIAN", median),
		overNumbers("MODE", mode),
		overNumbers("MODE.SNGL", mode),
		modeMult,
		overNumbers("STDEV", stdev),
		overNumbers("STDEV.S", stdev),
		overNumbers("STDEVP", stdevp),
		overNumbers("STDEV.P", stdevp),
		overNumbers("VAR", vars),
		overNumbers("VAR.S", vars),
		overNumbers("VARP", varp),
		overNumbers("VAR.P", varp),
		overValues("STDEVA", stdev),
		overValues("STDEVPA", stdevp),
		overValues("VARA", vars),
		overValues("VARPA", varp),
		overNumbers("DEVSQ", devsq),
		overNumbers("AVEDEV", avedev),
		overNumbers("GEOMEAN", positiveMean(math.Log, math.Exp)),
		overNumbers("HARMEAN", func(x []float64) Value {
			if len(x) == 0 {
				return ErrorValue(ErrorNA)
			}
			return positiveMean(reciprocalOf, reciprocalOf)(x)
		}),
		overNumbers("SKEW", skew(false)),
		overNumbers("SKEW.P", skew(true)),
		overNumbers("KURT", kurt),
		ofData("TRIMMEAN", trimmean),
		ofData("LARGE", func(x []float64, k float64) Value { return kth(x, k, true) }),
		ofData("SMALL", func(x []float64, k float64) Value { return kth(x, k, false) }),
		ofData("PERCENTILE", func(x []float64, k float64) Value { return percentile(x, k, false) }),
		ofData("PERCENTILE.INC", func(x []float64, k float64) Value { return percentile(x, k, false) }),
		ofData("PERCENTILE.EXC", func(x []float64, k float64) Value { return percentile(x, k, true) }),
		ofData("QUARTILE", func(x []float64, q float64) Value { return quartile(x, q, false) }),
		ofData("QUARTILE.INC", func(x []float64, q float64) Value { return quartile(x, q, false) }),
		ofData("QUARTILE.EXC", func(x []float64, q float64) Value { return quartile(x, q, true) }),
		percentRank(false),
		percentRank(true),
		ranking("RANK", false),
		ranking("RANK.EQ", false),
		ranking("RANK.AVG", true),
		Function{Name: "FREQUENCY", MinArgs: 2, MaxArgs: 2, Params: []ArgKind{ArgAny}, Eval: frequency},
		Function{Name: "PROB", MinArgs: 3, MaxArgs: 4, Params: []ArgKind{ArgArray, ArgArray, ArgAny}, Eval: prob},
		numeric("STANDARDIZE", 3, 3, standardize),
	)
	alias := percentRank(false)
	alias.Name = "PERCENTRANK"
	register(alias)
}
