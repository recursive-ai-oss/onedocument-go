package calc

// Aggregates. All take ArgAny arguments so that large references are read
// cell by cell rather than copied into arrays.

func init() {
	over := []ArgKind{ArgAny}
	register(
		Function{Name: "SUM", MinArgs: 1, MaxArgs: 255, Params: over, Eval: sum},
		Function{Name: "AVERAGE", MinArgs: 1, MaxArgs: 255, Params: over, Eval: average},
		Function{Name: "MIN", MinArgs: 1, MaxArgs: 255, Params: over, Eval: extreme(-1)},
		Function{Name: "MAX", MinArgs: 1, MaxArgs: 255, Params: over, Eval: extreme(1)},
		Function{Name: "COUNT", MinArgs: 1, MaxArgs: 255, Params: over, Eval: count},
		Function{Name: "COUNTA", MinArgs: 1, MaxArgs: 255, Params: over, Eval: countA},
	)
}

// Numbers calls visit for the numbers in a list of arguments, the way SUM,
// MIN and AVERAGE read them. In references and arrays only numbers count;
// text, logical values and blanks are skipped. An argument that is a single
// value is converted: TRUE is 1, "3" is 3, an omitted argument is 0, and
// other text is #VALUE!. The first error value met is returned.
func (c *Call) Numbers(args []Value, visit func(float64)) ErrorCode {
	if code := c.singles(args); code != 0 {
		return code
	}
	var failed ErrorCode
	each := func(v Value) bool {
		switch v.kind {
		case KindNumber:
			visit(v.num)
		case KindError:
			failed = v.code
			return false
		}
		return true
	}
	for _, a := range args {
		if a.kind == KindReference || a.kind == KindArray {
			c.Each(a, each)
		} else {
			f, code := c.Number(a)
			if code != 0 {
				return code
			}
			visit(f)
		}
		if failed != 0 {
			return failed
		}
	}
	return 0
}

func sum(c *Call, args []Value) Value {
	total := 0.0
	if code := c.Numbers(args, func(f float64) { total = addSnapped(total, f) }); code != 0 {
		return ErrorValue(code)
	}
	return NumberValue(total)
}

func average(c *Call, args []Value) Value {
	total, n := 0.0, 0
	if code := c.Numbers(args, func(f float64) { total = addSnapped(total, f); n++ }); code != 0 {
		return ErrorValue(code)
	}
	if n == 0 {
		return ErrorValue(ErrorDiv0)
	}
	return NumberValue(total / float64(n))
}

func extreme(sign float64) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		best, any := 0.0, false
		code := c.Numbers(args, func(f float64) {
			if !any || float64(f*sign) > float64(best*sign) {
				best, any = f, true
			}
		})
		if code != 0 {
			return ErrorValue(code)
		}
		return NumberValue(best)
	}
}

func count(c *Call, args []Value) Value {
	n := 0
	for _, a := range args {
		if a.kind == KindReference || a.kind == KindArray {
			c.Each(a, func(v Value) bool {
				if v.kind == KindNumber {
					n++
				}
				return true
			})
		} else if _, code := c.Number(a); code == 0 {
			n++
		}
	}
	return NumberValue(float64(n))
}

func countA(c *Call, args []Value) Value {
	n := 0
	for _, a := range args {
		if a.kind == KindReference || a.kind == KindArray {
			c.Each(a, func(v Value) bool {
				if v.kind != KindBlank {
					n++
				}
				return true
			})
		} else {
			n++
		}
	}
	return NumberValue(float64(n))
}

// singles reports a single value that is no number. Excel does so before any
// error inside a reference or an array, whatever the order of the arguments;
// errors among the single values keep their place.
func (c *Call) singles(args []Value) ErrorCode {
	for _, a := range args {
		switch a.kind {
		case KindError:
			return 0
		case KindText:
			if _, code := c.Number(a); code != 0 {
				return code
			}
		}
	}
	return 0
}
