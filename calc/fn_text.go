package calc

import "strings"

func init() {
	register(
		Function{Name: "LEN", MinArgs: 1, MaxArgs: 1, Eval: length},
		Function{Name: "CONCAT", MinArgs: 1, MaxArgs: 254, Params: []ArgKind{ArgAny}, Eval: concat},
	)
}

func length(_ *Call, args []Value) Value {
	s, code := ToText(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	return NumberValue(float64(textLen(s)))
}

func concat(c *Call, args []Value) Value {
	var b strings.Builder
	var failed ErrorCode
	units := 0
	add := func(v Value) bool {
		s, code := ToText(v)
		if code != 0 {
			failed = code
			return false
		}
		// Stop before building text that no cell could hold.
		if units += textLen(s); units > MaxTextLength {
			failed = ErrorValueError
			return false
		}
		b.WriteString(s)
		return true
	}
	for _, a := range args {
		c.Each(a, add)
		if failed != 0 {
			return ErrorValue(failed)
		}
	}
	return TextValue(b.String())
}
