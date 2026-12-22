package calc

// Helpers for functions whose arguments are all numbers.

// numeric makes a function of between min and max numbers. eval sees as many
// numbers as the call has arguments; an argument left empty is 0. As in Excel,
// the arguments are converted from the left and the first that fails is the
// result, so "a" before #NUM! gives #VALUE!.
func numeric(name string, min, max int, eval func(x []float64) Value) Function {
	return Function{Name: name, MinArgs: min, MaxArgs: max, HandlesErrors: true, Eval: func(c *Call, args []Value) Value {
		var buf [8]float64
		x := buf[:len(args)]
		for i, a := range args {
			f, code := c.Number(a)
			if code != 0 {
				return ErrorValue(code)
			}
			x[i] = f
		}
		return eval(x)
	}}
}

// toolpak is numeric for the functions that began in the Analysis ToolPak,
// which refuse logical values and arguments left empty.
func toolpak(name string, min, max int, eval func(x []float64) Value) Function {
	return Function{Name: name, MinArgs: min, MaxArgs: max, HandlesErrors: true, Eval: func(c *Call, args []Value) Value {
		var buf [8]float64
		x := buf[:len(args)]
		for i, a := range args {
			f, code := c.strict(a)
			if code != 0 {
				return ErrorValue(code)
			}
			x[i] = f
		}
		return eval(x)
	}}
}

// strict converts an argument of such a function.
func (c *Call) strict(a Value) (float64, ErrorCode) {
	switch {
	case a.missing:
		return 0, ErrorNA
	case a.kind == KindBool:
		return 0, ErrorValueError
	}
	return c.Number(a)
}

// unary1 makes a function of one number.
func unary1(name string, eval func(x float64) Value) Function {
	return numeric(name, 1, 1, func(x []float64) Value { return eval(x[0]) })
}

// arg returns x[i], or fallback when the call has no such argument.
func arg(x []float64, i int, fallback float64) float64 {
	if i < len(x) {
		return x[i]
	}
	return fallback
}

var numError = Value{kind: KindError, code: ErrorNum}
