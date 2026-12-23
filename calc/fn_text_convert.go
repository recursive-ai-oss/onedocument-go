package calc

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/numfmt"
)

// Conversion between values and text: VALUE, NUMBERVALUE, TEXT, FIXED,
// DOLLAR, VALUETOTEXT and ARRAYTOTEXT.

func init() {
	register(
		Function{Name: "VALUE", MinArgs: 1, MaxArgs: 1, Eval: valueFunc},
		Function{Name: "NUMBERVALUE", MinArgs: 1, MaxArgs: 3, Eval: numberValue},
		Function{Name: "TEXT", MinArgs: 2, MaxArgs: 2, Eval: textFormat},
		Function{Name: "FIXED", MinArgs: 1, MaxArgs: 3, Eval: fixed},
		Function{Name: "DOLLAR", MinArgs: 1, MaxArgs: 2, Eval: dollar},
		Function{Name: "VALUETOTEXT", MinArgs: 1, MaxArgs: 2, HandlesErrors: true, Eval: valueToText},
		Function{Name: "ARRAYTOTEXT", MinArgs: 1, MaxArgs: 2, Params: []ArgKind{ArgArray, ArgScalar}, HandlesErrors: true, Eval: arrayToText},
	)
}

func valueFunc(c *Call, args []Value) Value {
	if args[0].kind == KindBool {
		return ErrorValue(ErrorValueError)
	}
	f, code := c.Number(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	return NumberValue(f)
}

// numberValue is NUMBERVALUE(text, decimal_separator, group_separator).
func numberValue(c *Call, args []Value) Value {
	if args[0].kind == KindBool {
		return ErrorValue(ErrorValueError)
	}
	s, code := c.Text(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	separators := [2]rune{'.', ','}
	if l := c.e.locale; l != nil {
		separators[0], _ = utf8.DecodeRuneInString(l.Decimal)
		separators[1], _ = utf8.DecodeRuneInString(l.Group)
	}
	for i := range separators {
		if i+1 < len(args) && !args[i+1].missing {
			if separators[i], code = c.firstRune(args[i+1]); code != 0 {
				return ErrorValue(code)
			}
		}
	}
	decimal, group := separators[0], separators[1]
	if decimal == group && len(args) > 2 {
		return ErrorValue(ErrorValueError)
	}
	if args[0].kind == KindNumber {
		return args[0]
	}
	if len(s) > MaxTextLength {
		return ErrorValue(ErrorValueError)
	}
	s = strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, s)
	percents := 0
	for strings.HasSuffix(s, "%") {
		s, percents = s[:len(s)-1], percents+1
	}
	if s == "" && percents == 0 {
		return NumberValue(0)
	}
	whole, fraction, hasPoint := strings.Cut(s, string(decimal))
	if strings.ContainsRune(fraction, group) {
		return ErrorValue(ErrorValueError)
	}
	s = strings.ReplaceAll(whole, string(group), "")
	if s == "" && !hasPoint && percents == 0 {
		return NumberValue(0)
	}
	if hasPoint {
		if strings.ContainsRune(s, '.') || strings.ContainsRune(fraction, '.') {
			return ErrorValue(ErrorValueError)
		}
		s += "." + fraction
	}
	f, ok := parseAmount(s)
	if !ok {
		return ErrorValue(ErrorValueError)
	}
	for range min(percents, 400) {
		f /= 100
	}
	return NumberValue(f)
}

func (c *Call) numberOptions() numfmt.Options {
	o := numfmt.Options{Locale: c.e.locale}
	if c.Date1904() {
		o.DateSystem = numfmt.Date1904
	}
	return o
}

// textFormat is TEXT(value, format). Text that reads as a number is formatted
// as one, other text goes through the format's text section, and logical
// values stay as they are.
func textFormat(c *Call, args []Value) Value {
	v := args[0]
	code, failed := c.Text(args[1])
	if failed != 0 {
		return ErrorValue(failed)
	}
	if args[1].kind == KindBool {
		return ErrorValue(ErrorValueError)
	}
	if v.kind == KindBool {
		s, _ := c.Text(v)
		return TextValue(s)
	}
	number, text := v.num, v.kind == KindText
	if text {
		if f, ok := ParseNumber(v.str, c.NumberContext()); ok {
			number, text = f, false
		} else if v.str == "" {
			return v
		}
	}
	if code == "" {
		if text {
			return v
		}
		return TextValue("")
	}
	format, err := numfmt.ParseText(code)
	if err != nil {
		return ErrorValue(ErrorValueError)
	}
	var out string
	var result numfmt.Result
	if text {
		out, result = format.FormatText(v.str, c.numberOptions())
	} else {
		out, result = format.FormatNumber(number, c.numberOptions())
	}
	if result.Status != numfmt.OK {
		return ErrorValue(ErrorValueError)
	}
	c.Step(len(out) / 64)
	return textResult(out)
}

// roundPlaces rounds half away from zero at a number of decimals, which may
// be negative, on the 15 digits Excel shows.
func roundPlaces(f float64, places int) float64 {
	if f == 0 || places > 340 {
		return f
	}
	digits := strconv.FormatFloat(math.Abs(f), 'e', 14, 64)
	exp, _ := strconv.Atoi(digits[strings.IndexByte(digits, 'e')+1:])
	keep := exp + 1 + places // digits that stay
	if keep >= 15 {
		return f
	}
	if keep < 0 {
		return 0
	}
	mantissa := digits[:1] + digits[2:16]
	n := int64(0)
	for i := range keep {
		n = n*10 + int64(mantissa[i]-'0')
	}
	if mantissa[keep] >= '5' {
		n++
	}
	out, _ := strconv.ParseFloat(strconv.FormatInt(n, 10)+"e"+strconv.Itoa(-places), 64)
	return math.Copysign(out, f)
}

// decimalsArgument reads the number of decimals of FIXED and DOLLAR.
func (c *Call) decimalsArgument(args []Value) (int, ErrorCode) {
	if len(args) < 2 {
		return 2, 0
	}
	f, code := c.Number(args[1])
	if code != 0 {
		return 0, code
	}
	if f > 127 {
		return 0, ErrorValueError
	}
	return int(max(f, -400)), 0
}

func decimalCode(prefix string, decimals int) string {
	if decimals > 0 {
		prefix += "." + strings.Repeat("0", decimals)
	}
	return prefix
}

func (c *Call) formatRounded(f float64, decimals int, code string) Value {
	format, err := numfmt.Parse(code)
	if err != nil {
		return ErrorValue(ErrorValueError)
	}
	out, result := format.FormatNumber(roundPlaces(f, decimals), c.numberOptions())
	if result.Status != numfmt.OK {
		return ErrorValue(ErrorValueError)
	}
	return TextValue(out)
}

func fixed(c *Call, args []Value) Value {
	f, code := c.Number(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	decimals, code := c.decimalsArgument(args)
	if code != 0 {
		return ErrorValue(code)
	}
	plain := false
	if len(args) > 2 {
		if plain, code = ToBool(args[2]); code != 0 {
			return ErrorValue(code)
		}
	}
	format := "#,##0"
	if plain {
		format = "0"
	}
	return c.formatRounded(f, decimals, decimalCode(format, decimals))
}

func dollar(c *Call, args []Value) Value {
	f, code := c.Number(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	decimals, code := c.decimalsArgument(args)
	if code != 0 {
		return ErrorValue(code)
	}
	amount := decimalCode("$#,##0", decimals)
	return c.formatRounded(f, decimals, amount+";("+amount+")")
}

// writeValue writes a value for VALUETOTEXT and ARRAYTOTEXT. The strict form
// quotes text as a formula would write it.
func (c *Call) writeValue(b *strings.Builder, v Value, strict bool) {
	switch {
	case v.kind == KindError:
		b.WriteString(v.code.String())
	case v.kind == KindText && strict:
		b.WriteByte('"')
		b.WriteString(strings.ReplaceAll(v.str, `"`, `""`))
		b.WriteByte('"')
	default:
		s, _ := c.Text(v)
		b.WriteString(s)
	}
}

func valueToText(c *Call, args []Value) Value {
	if len(args) > 1 && args[1].kind == KindError {
		return args[1]
	}
	strict, code := c.option(args, 1, 0, 0, 1)
	if code != 0 {
		return ErrorValue(code)
	}
	var b strings.Builder
	c.writeValue(&b, args[0], strict == 1)
	c.Step(b.Len() / 64)
	return textResult(b.String())
}

// arrayToText is ARRAYTOTEXT(array, format): the values separated by ", ", or
// with format 1 an array constant.
func arrayToText(c *Call, args []Value) Value {
	if len(args) > 1 && args[1].kind == KindError {
		return args[1]
	}
	strict, code := c.option(args, 1, 0, 0, 1)
	if code != 0 {
		return ErrorValue(code)
	}
	values, cols := []Value{args[0]}, 1
	if a := args[0].Array(); a != nil {
		values, cols = a.data, a.cols
	}
	var b strings.Builder
	if strict == 1 {
		b.WriteByte('{')
	}
	for i, v := range values {
		c.Step(1)
		switch {
		case i == 0:
		case strict == 0:
			b.WriteString(", ")
		case i%cols == 0:
			b.WriteByte(';')
		default:
			b.WriteByte(',')
		}
		c.writeValue(&b, v, strict == 1)
		if b.Len() > 3*MaxTextLength {
			return ErrorValue(ErrorValueError)
		}
	}
	if strict == 1 {
		b.WriteByte('}')
	}
	return textResult(b.String())
}
