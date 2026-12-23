package calc

import "math"

// RAND and RANDBETWEEN.

// WithRandomSeed chooses the numbers that RAND, RANDBETWEEN and the other random
// functions give. A number depends only on the seed, on the cell the formula
// is in and on how many the formula has drawn before it, so an evaluation can
// be repeated and the order in which cells are computed does not matter. A
// recalculation that should give new numbers uses a new seed. The default is
// 0.
func WithRandomSeed(seed uint64) EvalOption {
	return evalOption(func(e *Evaluator) { e.seed = seed })
}

// Random returns the next random number of the evaluation, at least 0 and
// less than 1. See [WithRandomSeed].
func (c *Call) Random() float64 {
	h := mix(c.e.seed)
	for i := range len(c.at.Sheet) {
		h = mix(h ^ uint64(c.at.Sheet[i]))
	}
	h = mix(h ^ uint64(c.at.Row))
	h = mix(h ^ uint64(c.at.Column))
	h = mix(h ^ c.draws)
	c.draws++
	return float64(h>>11) * 0x1p-53
}

// mix is the finalizer of the SplitMix64 generator (Steele, Lea and Flood,
// "Fast splittable pseudorandom number generators", 2014).
func mix(z uint64) uint64 {
	z += 0x9e3779b97f4a7c15
	z = (z ^ z>>30) * 0xbf58476d1ce4e5b9
	z = (z ^ z>>27) * 0x94d049bb133111eb
	return z ^ z>>31
}

func init() {
	random := numeric("RAND", 0, 0, nil)
	random.Volatile = true
	random.Eval = func(c *Call, _ []Value) Value { return NumberValue(c.Random()) }
	between := Function{Name: "RANDBETWEEN", MinArgs: 2, MaxArgs: 2, Volatile: true, HandlesErrors: true, Eval: func(c *Call, args []Value) Value {
		var x [2]float64
		// Excel looks at the second argument first.
		for i := 1; i >= 0; i-- {
			f, code := c.strict(args[i])
			if code != 0 {
				return ErrorValue(code)
			}
			x[i] = f
		}
		lo, hi := math.Ceil(x[0]), math.Floor(x[1])
		if x[0] > x[1] {
			return numError
		}
		hi = max(hi, lo)
		return NumberValue(lo + math.Floor(float64(c.Random()*(hi-lo+1))))
	}}
	register(random, between)
}
