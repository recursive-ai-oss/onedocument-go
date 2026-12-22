package calc

import (
	"math"
	"strconv"
)

// Rounding. Excel rounds the decimal value it shows, which has at most 15
// significant digits, so that 2.675 rounded to two places is 2.68.

type roundMode uint8

const (
	roundHalf roundMode = iota // halves away from zero
	roundDown                  // towards zero
	roundUp                    // away from zero
)

// roundDigits rounds x to the given number of decimal places.
func roundDigits(x float64, places int, mode roundMode) float64 {
	if x == 0 {
		return 0
	}
	var buf [32]byte
	s := strconv.AppendFloat(buf[:0], math.Abs(x), 'e', 14, 64)
	// s is "d.dddddddddddddde±x".
	exp, _ := strconv.Atoi(string(s[17:]))
	var d [15]byte
	d[0] = s[0]
	copy(d[1:], s[2:16])
	keep := exp + 1 + places // digits that survive
	if keep >= 15 {
		return x
	}
	up := false
	switch mode {
	case roundHalf:
		up = keep >= 0 && d[keep] >= '5'
	case roundUp:
		for _, c := range d[max(keep, 0):] {
			up = up || c != '0'
		}
	}
	var n int64
	for _, c := range d[:max(keep, 0)] {
		n = n*10 + int64(c-'0')
	}
	if up {
		n++
	}
	if n == 0 {
		return 0
	}
	// n * 10^-places, read back so that the result is the nearest number.
	out := strconv.AppendInt(buf[:0], n, 10)
	out = append(out, 'e')
	out = strconv.AppendInt(out, int64(-places), 10)
	r, err := strconv.ParseFloat(string(out), 64)
	if err != nil {
		return math.Inf(1)
	}
	return math.Copysign(r, x)
}

// decimal15 returns the number that x shows with 15 significant digits.
func decimal15(x float64) float64 {
	if x == math.Trunc(x) && math.Abs(x) < 1e15 {
		return x
	}
	var buf [32]byte
	r, _ := strconv.ParseFloat(string(strconv.AppendFloat(buf[:0], x, 'e', 14, 64)), 64)
	return r
}

func places(d float64) int { return int(math.Trunc(max(-400, min(d, 400)))) }

func rounding(name string, mode roundMode, minArgs int) Function {
	return numeric(name, minArgs, 2, func(x []float64) Value {
		return NumberValue(roundDigits(x[0], places(arg(x, 1, 0)), mode))
	})
}

// multipleOf rounds x to a multiple of step with round, which is math.Floor or
// math.Ceil. The quotient is taken at 15 digits, so that 0.3 is a whole number
// of steps of 0.1.
func multipleOf(x, step float64, round func(float64) float64) Value {
	if x == 0 || step == 0 {
		return NumberValue(0)
	}
	q := x / step
	if math.IsInf(q, 0) {
		return numError
	}
	return NumberValue(decimal15(float64(round(decimal15(q)) * step)))
}

func roundNearest(q float64) float64 {
	return math.Copysign(math.Floor(math.Abs(q)+0.5), q)
}

// parity rounds away from zero to the next number that is even or odd.
func parity(name string, odd float64) Function {
	return unary1(name, func(x float64) Value {
		n := math.Ceil(decimal15(math.Abs(x)))
		if math.Mod(n, 2) != odd {
			n++
		}
		if x < 0 {
			n = -n
		}
		return NumberValue(n)
	})
}

func init() {
	register(
		rounding("ROUND", roundHalf, 2),
		rounding("ROUNDDOWN", roundDown, 2),
		rounding("ROUNDUP", roundUp, 2),
		rounding("TRUNC", roundDown, 1),
		unary1("INT", func(x float64) Value { return NumberValue(math.Floor(decimal15(x))) }),
		parity("EVEN", 0),
		parity("ODD", 1),
		toolpak("MROUND", 2, 2, func(x []float64) Value {
			if float64(math.Copysign(1, x[0])*math.Copysign(1, x[1])) < 0 && x[0] != 0 && x[1] != 0 {
				return numError
			}
			return multipleOf(x[0], x[1], roundNearest)
		}),
		numeric("CEILING", 2, 2, func(x []float64) Value {
			if x[0] > 0 && x[1] < 0 {
				return numError
			}
			return multipleOf(x[0], x[1], math.Ceil)
		}),
		numeric("FLOOR", 2, 2, func(x []float64) Value {
			switch {
			case x[0] == 0:
				return NumberValue(0)
			case x[1] == 0:
				return ErrorValue(ErrorDiv0)
			case x[0] > 0 && x[1] < 0:
				return numError
			}
			return multipleOf(x[0], x[1], math.Floor)
		}),
		precise("CEILING.PRECISE", math.Ceil),
		precise("ISO.CEILING", math.Ceil),
		precise("FLOOR.PRECISE", math.Floor),
		numeric("CEILING.MATH", 1, 3, func(x []float64) Value {
			if x[0] < 0 && arg(x, 2, 0) != 0 {
				return multipleOf(x[0], math.Abs(arg(x, 1, 1)), math.Floor)
			}
			return multipleOf(x[0], math.Abs(arg(x, 1, 1)), math.Ceil)
		}),
		numeric("FLOOR.MATH", 1, 3, func(x []float64) Value {
			if x[0] < 0 && arg(x, 2, 0) != 0 {
				return multipleOf(x[0], math.Abs(arg(x, 1, 1)), math.Ceil)
			}
			return multipleOf(x[0], math.Abs(arg(x, 1, 1)), math.Floor)
		}),
	)
}

// precise rounds in one direction whatever the signs are.
func precise(name string, round func(float64) float64) Function {
	return numeric(name, 1, 2, func(x []float64) Value {
		return multipleOf(x[0], math.Abs(arg(x, 1, 1)), round)
	})
}
