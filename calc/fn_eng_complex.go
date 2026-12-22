package calc

import (
	"math"
	"strings"

	"recursiveai.org/go/onedocument/internal/special"
)

// Complex numbers, which Excel holds as text such as "3+4i".

type complexNumber struct {
	re, im float64
	// suffix is 'i' or 'j', or 0 when the number has no imaginary unit.
	suffix byte
}

// parseComplex reads "a", "bi" or "a+bi", with i or j.
func parseComplex(s string) (z complexNumber, ok bool) {
	s = trimAroundSigns(s)
	if s == "" || len(s) > 255 {
		return z, false
	}
	last := s[len(s)-1]
	if last != 'i' && last != 'j' {
		z.re, ok = plainNumber(s)
		return z, ok
	}
	z.suffix = last
	s = s[:len(s)-1]
	// The imaginary part starts at the last sign that does not belong to an
	// exponent.
	split := 0
	for i := len(s) - 1; i > 0; i-- {
		if (s[i] == '+' || s[i] == '-') && s[i-1] != 'e' && s[i-1] != 'E' {
			split = i
			break
		}
	}
	re, im := s[:split], s[split:]
	if re != "" {
		if z.re, ok = plainNumber(re); !ok {
			return z, false
		}
	}
	switch im {
	case "", "+":
		z.im = 1
		return z, true
	case "-":
		z.im = -1
		return z, true
	}
	z.im, ok = plainNumber(im)
	return z, ok
}

// trimAroundSigns drops the spaces Excel ignores: at the ends and beside the
// sign between the parts.
func trimAroundSigns(s string) string {
	if len(s) > 255 || !strings.Contains(s, " ") {
		return s
	}
	s = strings.Trim(s, " ")
	for _, sign := range []string{"+", "-"} {
		for strings.Contains(s, " "+sign) || strings.Contains(s, sign+" ") {
			s = strings.ReplaceAll(strings.ReplaceAll(s, " "+sign, sign), sign+" ", sign)
		}
	}
	return s
}

// plainNumber reads a number written without decorations.
func plainNumber(s string) (float64, bool) {
	for i := range len(s) {
		if c := s[i]; !isDigit(c) && !strings.ContainsRune("+-.eE", rune(c)) {
			return 0, false
		}
	}
	return parseAmount(s)
}

func (z complexNumber) value() Value {
	if math.IsNaN(z.re) || math.IsNaN(z.im) || math.IsInf(z.re, 0) || math.IsInf(z.im, 0) {
		return numError
	}
	suffix := "i"
	if z.suffix == 'j' {
		suffix = "j"
	}
	re, im := partText(z.re), partText(z.im)
	switch im {
	case "0":
		return TextValue(re)
	case "1":
		im = ""
	case "-1":
		im = "-"
	}
	switch {
	case re == "0":
		return TextValue(im + suffix)
	case !strings.HasPrefix(im, "-"):
		im = "+" + im
	}
	return TextValue(re + im + suffix)
}

// partText writes a part of a complex number. Excel keeps plain notation one
// decimal further here than in other text.
func partText(x float64) string {
	s := FormatNumber(x)
	if mantissa, ok := strings.CutSuffix(s, "E-05"); ok {
		sign, digits := "", strings.Replace(mantissa, ".", "", 1)
		if digits[0] == '-' {
			sign, digits = "-", digits[1:]
		}
		if len(digits) <= 15 {
			return sign + "0.0000" + digits
		}
	}
	return s
}

// complexArg reads a value as a complex number.
func complexArg(v Value) (complexNumber, ErrorCode) {
	switch v.kind {
	case KindNumber:
		return complexNumber{re: v.num}, 0
	case KindBlank:
		if v.missing {
			return complexNumber{}, ErrorNA
		}
		return complexNumber{}, 0
	case KindText:
		if z, ok := parseComplex(v.str); ok {
			return z, 0
		}
		return complexNumber{}, ErrorNum
	case KindError:
		return complexNumber{}, v.code
	}
	return complexNumber{}, ErrorValueError
}

// ofComplex makes a function of one complex number.
func ofComplex(name string, eval func(z complexNumber) Value) Function {
	return Function{Name: name, MinArgs: 1, MaxArgs: 1, Eval: func(_ *Call, args []Value) Value {
		z, code := complexArg(args[0])
		if code != 0 {
			return ErrorValue(code)
		}
		return eval(z)
	}}
}

func complexMap(name string, f func(a, b float64) (re, im float64)) Function {
	return ofComplex(name, func(z complexNumber) Value {
		z.re, z.im = f(z.re, z.im)
		return z.value()
	})
}

func product2(a, b, c, d float64) (float64, float64) {
	return float64(a*c) - float64(b*d), float64(a*d) + float64(b*c)
}

// quotient divides a+bi by c+di, and reports false for division by zero.
func quotient(a, b, c, d float64) (re, im float64, ok bool) {
	n := float64(c*c) + float64(d*d)
	if n == 0 {
		return 0, 0, false
	}
	return (float64(a*c) + float64(b*d)) / n, (float64(b*c) - float64(a*d)) / n, true
}

// The sines and cosines work in double-double and round once, so that both
// parts are good to the last bit.
func angle(x float64) (sin, cos special.DD) {
	if math.Abs(x) < 1<<20 {
		return special.Sincos(special.D(x))
	}
	s, c := sincos(x)
	return special.D(s), special.D(c)
}

func sineParts(a, b float64) (re, im special.DD) {
	s, c := angle(a)
	sh, ch := special.Sinhcosh(special.D(b))
	return s.Mul(ch), c.Mul(sh)
}

func cosineParts(a, b float64) (re, im special.DD) {
	s, c := angle(a)
	sh, ch := special.Sinhcosh(special.D(b))
	return c.Mul(ch), s.Mul(sh).Neg()
}

func sinhParts(a, b float64) (re, im special.DD) {
	s, c := angle(b)
	sh, ch := special.Sinhcosh(special.D(a))
	return sh.Mul(c), ch.Mul(s)
}

func coshParts(a, b float64) (re, im special.DD) {
	s, c := angle(b)
	sh, ch := special.Sinhcosh(special.D(a))
	return ch.Mul(c), sh.Mul(s)
}

func rounded(parts func(a, b float64) (special.DD, special.DD)) func(a, b float64) (float64, float64) {
	return func(a, b float64) (float64, float64) {
		re, im := parts(a, b)
		return re.Hi, im.Hi
	}
}

// modulus is the absolute value as Excel computes it, which overflows for very
// large parts.
func modulus(a, b float64) float64 { return math.Sqrt(float64(a*a) + float64(b*b)) }

// The tangents and reciprocals are written with functions of the doubled
// argument: tan(a+bi) = (sin 2a + i sinh 2b) / (cos 2a + cosh 2b), and so on.
// Where the hyperbolic cosine overflows they take their limits.

func tangents(name string, sign float64) Function {
	return ofComplex(name, func(z complexNumber) Value {
		s, c := angle(float64(2 * z.re))
		y := float64(2 * z.im)
		sh, ch := special.Sinhcosh(special.D(y))
		if math.IsInf(ch.Hi, 0) {
			z.re, z.im = 0, math.Copysign(1, y)*sign
			return z.value()
		}
		d := ch.Add(c.Times(sign))
		if d.Hi == 0 {
			return numError
		}
		z.re, z.im = s.Div(d).Hi, sign*sh.Div(d).Hi
		return z.value()
	})
}

// reciprocals are 1/f for the sines and cosines: num gives the parts over
// cosh(double)+sign*cos(other).
func reciprocals(name string, sign float64, hyperbolic bool, num func(a, b float64) (re, im special.DD)) Function {
	return ofComplex(name, func(z complexNumber) Value {
		wide, turn := float64(2*z.im), float64(2*z.re)
		if hyperbolic {
			wide, turn = turn, wide
		}
		_, ch := special.Sinhcosh(special.D(wide))
		if math.IsInf(ch.Hi, 0) {
			z.re, z.im = 0, 0
			return z.value()
		}
		_, c := angle(turn)
		d := ch.Add(c.Times(sign))
		if d.Hi == 0 {
			return numError
		}
		re, im := num(z.re, z.im)
		z.re, z.im = re.Times(2).Div(d).Hi, im.Times(-2).Div(d).Hi
		return z.value()
	})
}

func logarithm(name string, base float64) Function {
	return ofComplex(name, func(z complexNumber) Value {
		if z.re == 0 && z.im == 0 {
			return numError
		}
		// A modulus whose square is out of range is so in Excel as well.
		square := special.Prod(z.re, z.re).Add(special.Prod(z.im, z.im))
		re, im := special.Log(square).Times(0.5), special.Atan2(z.im, z.re)
		if math.IsInf(square.Hi, 0) || square.Hi == 0 {
			re = special.D(math.Log(modulus(z.re, z.im)))
		}
		if base != 0 {
			scale := special.Log(special.D(base))
			if !math.IsInf(re.Hi, 0) {
				re = re.Div(scale)
			}
			im = im.Div(scale)
		}
		z.re, z.im = re.Hi, im.Hi
		return z.value()
	})
}

// polarPower raises a+bi to a real power through its polar form, as Excel does:
// the square root of -4 keeps a tiny real part.
func polarPower(z complexNumber, n float64) Value {
	r := modulus(z.re, z.im)
	if r == 0 {
		if n <= 0 {
			return numError
		}
		z.re, z.im = 0, 0
		return z.value()
	}
	t := math.Atan2(z.im, z.re)
	r = math.Pow(r, n)
	angle := float64(n * t)
	sin, cos := sincos(angle)
	z.re, z.im = float64(r*cos), float64(r*sin)
	return z.value()
}

// reduceComplex folds the complex numbers of all arguments, which may be
// ranges, and checks that they agree on the imaginary unit.
func reduceComplex(name string, start float64, op func(a, b, c, d float64) (float64, float64)) Function {
	return Function{Name: name, MinArgs: 1, MaxArgs: 255, Params: []ArgKind{ArgAny}, Eval: func(c *Call, args []Value) Value {
		total := complexNumber{re: start}
		var failed ErrorCode
		if args[0].missing {
			return ErrorValue(ErrorNA)
		}
		for _, a := range args {
			if a.missing {
				continue
			}
			c.Each(a, func(v Value) bool {
				z, code := complexArg(v)
				switch {
				case code != 0:
					failed = code
				case z.suffix != 0 && total.suffix != 0 && z.suffix != total.suffix:
					failed = ErrorValueError
				default:
					total.suffix = max(total.suffix, z.suffix)
					total.re, total.im = op(total.re, total.im, z.re, z.im)
				}
				return failed == 0
			})
			if failed != 0 {
				return ErrorValue(failed)
			}
		}
		// A sum that overflows is #NUM!, a product #VALUE!.
		if math.IsInf(total.re, 0) || math.IsInf(total.im, 0) || math.IsNaN(total.re) || math.IsNaN(total.im) {
			if start == 0 {
				return numError
			}
			return ErrorValue(ErrorValueError)
		}
		return total.value()
	}}
}

// binaryComplex makes a function of two complex numbers.
func binaryComplex(name string, eval func(x, y complexNumber) Value) Function {
	return Function{Name: name, MinArgs: 2, MaxArgs: 2, Eval: func(_ *Call, args []Value) Value {
		x, code := complexArg(args[0])
		if code != 0 {
			return ErrorValue(code)
		}
		y, code := complexArg(args[1])
		if code != 0 {
			return ErrorValue(code)
		}
		if x.suffix != 0 && y.suffix != 0 && x.suffix != y.suffix {
			return numError
		}
		x.suffix = max(x.suffix, y.suffix)
		return eval(x, y)
	}}
}

func complexFunc(c *Call, args []Value) Value {
	var z complexNumber
	for i, p := range []*float64{&z.re, &z.im} {
		x, code := c.strict(args[i])
		if code != 0 {
			return ErrorValue(code)
		}
		*p = x
	}
	if len(args) > 2 && !args[2].missing {
		switch v := args[2]; {
		case v.kind == KindError:
			return v
		case v.kind == KindText && (v.str == "i" || v.str == "j"):
			z.suffix = v.str[0]
		case v.kind == KindText && v.str == "":
		default:
			return ErrorValue(ErrorValueError)
		}
	}
	return z.value()
}

func init() {
	register(
		Function{Name: "COMPLEX", MinArgs: 2, MaxArgs: 3, HandlesErrors: true, Eval: complexFunc},
		ofComplex("IMREAL", func(z complexNumber) Value { return NumberValue(z.re) }),
		ofComplex("IMAGINARY", func(z complexNumber) Value { return NumberValue(z.im) }),
		ofComplex("IMABS", func(z complexNumber) Value { return NumberValue(math.Hypot(z.re, z.im)) }),
		ofComplex("IMARGUMENT", func(z complexNumber) Value {
			if z.re == 0 && z.im == 0 {
				return ErrorValue(ErrorDiv0)
			}
			return NumberValue(math.Atan2(z.im, z.re))
		}),
		complexMap("IMCONJUGATE", func(a, b float64) (float64, float64) { return a, -b }),
		complexMap("IMSIN", rounded(sineParts)),
		complexMap("IMCOS", rounded(cosineParts)),
		complexMap("IMSINH", rounded(sinhParts)),
		complexMap("IMCOSH", rounded(coshParts)),
		complexMap("IMEXP", func(a, b float64) (float64, float64) {
			e := math.Exp(a)
			return float64(e * math.Cos(b)), float64(e * math.Sin(b))
		}),
		tangents("IMTAN", 1),
		tangents("IMCOT", -1),
		reciprocals("IMSEC", 1, false, cosineParts),
		reciprocals("IMCSC", -1, false, sineParts),
		reciprocals("IMSECH", 1, true, coshParts),
		reciprocals("IMCSCH", -1, true, sinhParts),
		logarithm("IMLN", 0),
		logarithm("IMLOG10", 10),
		logarithm("IMLOG2", 2),
		ofComplex("IMSQRT", func(z complexNumber) Value {
			if z.re == 0 && z.im == 0 {
				return z.value()
			}
			return polarPower(z, 0.5)
		}),
		Function{Name: "IMPOWER", MinArgs: 2, MaxArgs: 2, Eval: func(c *Call, args []Value) Value {
			z, code := complexArg(args[0])
			if code != 0 {
				return ErrorValue(code)
			}
			n, code := c.strict(args[1])
			if code != 0 {
				return ErrorValue(code)
			}
			return polarPower(z, n)
		}},
		binaryComplex("IMDIV", func(x, y complexNumber) Value {
			var ok bool
			if x.re, x.im, ok = quotient(x.re, x.im, y.re, y.im); !ok {
				return numError
			}
			return x.value()
		}),
		binaryComplex("IMSUB", func(x, y complexNumber) Value {
			x.re, x.im = x.re-y.re, x.im-y.im
			return x.value()
		}),
		reduceComplex("IMSUM", 0, func(a, b, c, d float64) (float64, float64) { return a + c, b + d }),
		reduceComplex("IMPRODUCT", 1, product2),
	)
}
