package calc

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/special"
)

// Engineering: number bases, bits, DELTA, GESTEP, error and Bessel functions.
// These functions began in the Analysis ToolPak and refuse logical values.

// numberBase is a radix with the width of its ten-digit two's complement.
type numberBase struct {
	name  string
	radix int
}

var numberBases = [...]numberBase{{"BIN", 2}, {"OCT", 8}, {"DEC", 10}, {"HEX", 16}}

// limit is the first number too large for ten digits of the radix.
func (b numberBase) limit() int64 {
	l := int64(1)
	for range 10 {
		l *= int64(b.radix)
	}
	return l
}

// readDigits reads a number written in the radix, where the upper half of the
// ten-digit numbers are the negative ones.
func (c *Call) readDigits(v Value, b numberBase) (int64, ErrorCode) {
	if v.missing {
		return 0, ErrorNA
	}
	var s string
	switch v.kind {
	case KindBool:
		return 0, ErrorValueError
	case KindError:
		return 0, v.code
	case KindNumber:
		s = FormatNumber(v.num)
	case KindText:
		s = v.str
	}
	if s == "" {
		return 0, 0
	}
	if len(s) > 10 || s[0] == '+' || s[0] == '-' {
		return 0, ErrorNum
	}
	n, err := strconv.ParseInt(s, b.radix, 64)
	if err != nil {
		return 0, ErrorNum
	}
	if n >= b.limit()/2 {
		n -= b.limit()
	}
	return n, 0
}

func conversion(from, to numberBase) Function {
	f := Function{Name: from.name + "2" + to.name, MinArgs: 1, MaxArgs: 2, HandlesErrors: true}
	if to.radix == 10 {
		f.MaxArgs = 1
	}
	f.Eval = func(c *Call, args []Value) Value {
		var n int64
		if from.radix == 10 {
			x, code := c.strict(args[0])
			if code != 0 {
				return ErrorValue(code)
			}
			x = math.Trunc(x)
			if x < -0x1p40 || x > 0x1p40 {
				return numError
			}
			n = int64(x)
		} else {
			var code ErrorCode
			if n, code = c.readDigits(args[0], from); code != 0 {
				return ErrorValue(code)
			}
		}
		if to.radix == 10 {
			return NumberValue(float64(n))
		}
		places := -1
		if len(args) > 1 {
			x, code := c.strict(args[1])
			if code != 0 {
				return ErrorValue(code)
			}
			x = math.Trunc(x)
			if x < 1 || x > 10 {
				return numError
			}
			places = int(x)
		}
		if n < -to.limit()/2 || n >= to.limit()/2 {
			return numError
		}
		negative := n < 0
		if negative {
			n += to.limit()
		}
		s := strings.ToUpper(strconv.FormatInt(n, to.radix))
		// A negative number always fills all ten digits.
		if places >= 0 && !negative {
			if len(s) > places {
				return numError
			}
			s = strings.Repeat("0", places-len(s)) + s
		}
		return TextValue(s)
	}
	return f
}

// bitLimit bounds the operands of the bit functions.
const bitLimit = 1 << 48

func bitwise(name string, op func(a, b uint64) uint64) Function {
	return numeric(name, 2, 2, func(x []float64) Value {
		for _, v := range x {
			if v < 0 || v >= bitLimit || v != math.Trunc(v) {
				return numError
			}
		}
		return NumberValue(float64(op(uint64(x[0]), uint64(x[1]))))
	})
}

func shift(name string, direction float64) Function {
	return numeric(name, 2, 2, func(x []float64) Value {
		n, by := x[0], math.Trunc(x[1])
		if n < 0 || n >= bitLimit || n != math.Trunc(n) || math.Abs(by) > 53 {
			return numError
		}
		// Excel gives 0 for the widest shift it accepts.
		if math.Abs(by) == 53 {
			return NumberValue(0)
		}
		// Times or divided by a power of two, which is exact.
		r := math.Floor(math.Ldexp(n, int(by*direction)))
		if r >= bitLimit {
			return numError
		}
		return NumberValue(r)
	})
}

// bessel makes a function of x and a whole order.
func bessel(name string, eval func(c *Call, x float64, n int) float64, positive bool) Function {
	f := toolpak(name, 2, 2, nil)
	f.Eval = func(c *Call, args []Value) Value {
		var x [2]float64
		for i, a := range args {
			v, code := c.strict(a)
			if code != 0 {
				return ErrorValue(code)
			}
			x[i] = v
		}
		order := math.Trunc(x[1])
		if order < 0 || (positive && x[0] <= 0) || math.Abs(x[0]) >= 1<<27 || order > 1e7 {
			return numError
		}
		c.Step(int(order))
		return NumberValue(eval(c, x[0], int(order)))
	}
	return f
}

func erf(x []float64) Value {
	if len(x) == 1 {
		return NumberValue(math.Erf(x[0]))
	}
	// Above zero the difference of the complements keeps the digits.
	if x[0] > 0.5 && x[1] > 0.5 {
		return NumberValue(math.Erfc(x[0]) - math.Erfc(x[1]))
	}
	return NumberValue(math.Erf(x[1]) - math.Erf(x[0]))
}

func init() {
	for _, from := range numberBases {
		for _, to := range numberBases {
			if from != to {
				register(conversion(from, to))
			}
		}
	}
	step := func(c *Call) func() { return func() { c.Step(1) } }
	register(
		bitwise("BITAND", func(a, b uint64) uint64 { return a & b }),
		bitwise("BITOR", func(a, b uint64) uint64 { return a | b }),
		bitwise("BITXOR", func(a, b uint64) uint64 { return a ^ b }),
		shift("BITLSHIFT", 1),
		shift("BITRSHIFT", -1),
		toolpak("DELTA", 1, 2, func(x []float64) Value {
			if x[0] == arg(x, 1, 0) {
				return NumberValue(1)
			}
			return NumberValue(0)
		}),
		toolpak("GESTEP", 1, 2, func(x []float64) Value {
			if x[0] >= arg(x, 1, 0) {
				return NumberValue(1)
			}
			return NumberValue(0)
		}),
		toolpak("ERF", 1, 2, erf),
		toolpak("ERF.PRECISE", 1, 1, erf),
		toolpak("ERFC", 1, 1, func(x []float64) Value { return NumberValue(math.Erfc(x[0])) }),
		toolpak("ERFC.PRECISE", 1, 1, func(x []float64) Value { return NumberValue(math.Erfc(x[0])) }),
		bessel("BESSELJ", func(_ *Call, x float64, n int) float64 { return math.Jn(n, x) }, false),
		bessel("BESSELY", func(_ *Call, x float64, n int) float64 { return math.Yn(n, x) }, true),
		bessel("BESSELI", func(c *Call, x float64, n int) float64 { return special.BesselI(x, n, step(c)) }, false),
		bessel("BESSELK", func(c *Call, x float64, n int) float64 { return special.BesselK(x, n, step(c)) }, true),
	)
}
