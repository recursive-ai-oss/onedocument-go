package calc

import (
	"math"
	"strconv"
	"strings"
)

// Number theory, number bases and Roman numerals.

const maxExact = 1 << 53

// factorial returns n! for a whole n from 0 to 170, and +Inf above.
func factorial(n float64) float64 {
	if n > 170 {
		return math.Inf(1)
	}
	r := 1.0
	for i := 2.0; i <= n; i++ {
		r = float64(r * i)
	}
	return r
}

// combinations returns the binomial coefficient of whole 0 <= k <= n.
func combinations(n, k float64) float64 {
	k = min(k, n-k)
	r := 1.0
	for i := 1.0; i <= k; i++ {
		// Each step is a whole number while it stays below 2^53.
		r = float64(r*(n-k+i)) / i
		if r < maxExact {
			r = math.Round(r)
		}
		if math.IsInf(r, 0) {
			break
		}
	}
	return r
}

// wholes collects the arguments of GCD, LCM and MULTINOMIAL: numbers from 0,
// truncated. They refuse logical values wherever they come from.
func (c *Call) wholes(args []Value, visit func(float64)) ErrorCode {
	// Every argument is checked for its type before any for its range.
	var failed ErrorCode
	outside := false
	one := func(v Value) bool {
		switch v.kind {
		case KindBlank:
			return true
		case KindError:
			failed = v.code
		default:
			f, code := c.Number(v)
			switch {
			case v.kind == KindBool:
				failed = ErrorValueError
			case code != 0:
				failed = code
			case f < 0 || f >= maxExact:
				outside = true
			default:
				visit(math.Trunc(f))
			}
		}
		return failed == 0
	}
	for _, a := range args {
		if a.missing {
			return ErrorNA
		}
		c.Each(a, one)
		if failed != 0 {
			return failed
		}
	}
	if outside {
		return ErrorNum
	}
	return 0
}

func gcd(a, b float64) float64 {
	for b != 0 {
		a, b = b, math.Mod(a, b)
	}
	return a
}

func gcdFunc(c *Call, args []Value) Value {
	r := 0.0
	if code := c.wholes(args, func(f float64) { r = gcd(r, f) }); code != 0 {
		return ErrorValue(code)
	}
	return NumberValue(r)
}

func lcmFunc(c *Call, args []Value) Value {
	r, over := 1.0, false
	code := c.wholes(args, func(f float64) {
		if r == 0 || f == 0 {
			r = 0
			return
		}
		r = float64(r / gcd(r, f) * f)
		over = over || r >= maxExact
	})
	switch {
	case code != 0:
		return ErrorValue(code)
	case over:
		return numError
	}
	return NumberValue(r)
}

func multinomial(c *Call, args []Value) Value {
	sum, r := 0.0, 1.0
	code := c.wholes(args, func(f float64) {
		sum += f
		if f <= 1e6 && sum <= 1e9 {
			c.Step(int(f))
			r = float64(r * combinations(sum, f))
		} else {
			r = math.Inf(1)
		}
	})
	if code != 0 {
		return ErrorValue(code)
	}
	return NumberValue(r)
}

func base(x []float64) Value {
	n, radix, length := math.Trunc(x[0]), math.Trunc(x[1]), math.Trunc(arg(x, 2, 0))
	if n < 0 || n >= maxExact || radix < 2 || radix > 36 || length < 0 || length > 255 {
		return numError
	}
	s := strings.ToUpper(strconv.FormatInt(int64(n), int(radix)))
	// Excel writes no digit for 0 when a length of 0 is asked for.
	if n == 0 && len(x) > 2 && length == 0 {
		s = ""
	}
	if pad := int(length) - len(s); pad > 0 {
		s = strings.Repeat("0", pad) + s
	}
	return TextValue(s)
}

func decimalFunc(c *Call, args []Value) Value {
	text, code := c.Text(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	radix, code := c.Number(args[1])
	if code != 0 {
		return ErrorValue(code)
	}
	radix = math.Trunc(radix)
	if radix < 2 || radix > 36 {
		return numError
	}
	if len(text) > 255 {
		return ErrorValue(ErrorValueError)
	}
	r := 0.0
	for _, ch := range strings.TrimLeft(text, " \t") {
		d, err := strconv.ParseUint(string(ch), int(radix), 8)
		if err != nil {
			return numError
		}
		r = float64(r*radix) + float64(d)
	}
	return NumberValue(r)
}

const romanSymbols = "IVXLCDM"

var romanValues = [...]int{1, 5, 10, 50, 100, 500, 1000}

// romanPairs are the subtractive pairs, as indexes into romanSymbols, that
// each form of ROMAN adds to those of the form before it. Microsoft's page
// shows the effect on 499: CDXCIX, LDVLIV, XDIX, VDIV, ID.
var romanPairs = [5][][2]int{
	{{0, 1}, {0, 2}, {2, 3}, {2, 4}, {4, 5}, {4, 6}},
	{{1, 3}, {1, 4}, {3, 5}, {3, 6}},
	{{0, 3}, {0, 4}, {2, 5}, {2, 6}},
	{{1, 5}, {1, 6}},
	{{0, 5}, {0, 6}},
}

// roman writes n, from 0 to 3999, taking the largest symbol or pair that fits.
func roman(n, form int) string {
	var b strings.Builder
	for n > 0 {
		best, text := 0, ""
		for i, v := range romanValues {
			if v <= n && v > best {
				best, text = v, romanSymbols[i:i+1]
			}
		}
		for _, pairs := range romanPairs[:form+1] {
			for _, p := range pairs {
				if v := romanValues[p[1]] - romanValues[p[0]]; v <= n && v > best {
					best, text = v, string([]byte{romanSymbols[p[0]], romanSymbols[p[1]]})
				}
			}
		}
		b.WriteString(text)
		n -= best
	}
	return b.String()
}

func romanFunc(c *Call, args []Value) Value {
	n, code := c.Number(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	form := 0.0
	if len(args) > 1 {
		v := args[1]
		// TRUE is the classic form and FALSE the most concise one.
		if v.kind == KindBool {
			form = 4 * (1 - v.num)
		} else if form, code = c.Number(v); code != 0 {
			return ErrorValue(code)
		}
	}
	n, form = math.Trunc(n), math.Trunc(form)
	if n < 0 || n > 3999 || form < 0 || form > 4 {
		return ErrorValue(ErrorValueError)
	}
	return TextValue(roman(int(n), int(form)))
}

func arabic(_ *Call, args []Value) Value {
	v := args[0]
	if v.kind != KindText && v.kind != KindBlank {
		return ErrorValue(ErrorValueError)
	}
	if len(v.str) > 255 {
		return ErrorValue(ErrorValueError)
	}
	s, negative := strings.CutPrefix(strings.ToUpper(strings.TrimSpace(v.str)), "-")
	total, largest := 0, 0
	for i := len(s) - 1; i >= 0; i-- {
		k := strings.IndexByte(romanSymbols, s[i])
		if k < 0 {
			return ErrorValue(ErrorValueError)
		}
		// A symbol written before a larger one is taken away from it.
		if d := romanValues[k]; d < largest {
			total -= d
		} else {
			total, largest = total+d, d
		}
	}
	if negative {
		total = -total
	}
	return NumberValue(float64(total))
}

func init() {
	list := []ArgKind{ArgAny}
	register(
		unary1("FACT", func(x float64) Value {
			if x < 0 {
				return numError
			}
			return NumberValue(factorial(math.Trunc(x)))
		}),
		toolpak("FACTDOUBLE", 1, 1, func(x []float64) Value {
			n := math.Trunc(x[0])
			switch {
			case x[0] < -1:
				return numError
			case n > 300:
				return numError
			}
			r := 1.0
			for i := n; i > 1; i -= 2 {
				r = float64(r * i)
			}
			return NumberValue(r)
		}),
		numeric("COMBIN", 2, 2, func(x []float64) Value {
			n, k := math.Trunc(x[0]), math.Trunc(x[1])
			if n < 0 || k < 0 || k > n {
				return numError
			}
			return NumberValue(combinations(n, k))
		}),
		numeric("COMBINA", 2, 2, func(x []float64) Value {
			n, k := math.Trunc(x[0]), math.Trunc(x[1])
			switch {
			case n < 0 || k < 0 || (n == 0 && k > 0):
				return numError
			case k == 0:
				return NumberValue(1)
			}
			return NumberValue(combinations(n+k-1, k))
		}),
		numeric("PERMUT", 2, 2, func(x []float64) Value {
			n, k := math.Trunc(x[0]), math.Trunc(x[1])
			if x[0] < 0 || k < 0 || k > n {
				return numError
			}
			r := 1.0
			for i := n - k + 1; i <= n && !math.IsInf(r, 0); i++ {
				r = float64(r * i)
			}
			return NumberValue(r)
		}),
		numeric("PERMUTATIONA", 2, 2, func(x []float64) Value {
			n, k := math.Trunc(x[0]), math.Trunc(x[1])
			if x[0] < 0 || x[1] < 0 {
				return numError
			}
			return NumberValue(math.Pow(n, k))
		}),
		Function{Name: "MULTINOMIAL", MinArgs: 1, MaxArgs: 255, Params: list, Eval: multinomial},
		Function{Name: "GCD", MinArgs: 1, MaxArgs: 255, Params: list, Eval: gcdFunc},
		Function{Name: "LCM", MinArgs: 1, MaxArgs: 255, Params: list, Eval: lcmFunc},
		numeric("BASE", 2, 3, base),
		Function{Name: "DECIMAL", MinArgs: 2, MaxArgs: 2, HandlesErrors: true, Eval: decimalFunc},
		Function{Name: "ROMAN", MinArgs: 1, MaxArgs: 2, HandlesErrors: true, Eval: romanFunc},
		Function{Name: "ARABIC", MinArgs: 1, MaxArgs: 1, Eval: arabic},
	)
}
