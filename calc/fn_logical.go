package calc

func init() {
	over := []ArgKind{ArgAny}
	register(
		Function{Name: "IF", MinArgs: 2, MaxArgs: 3, Lazy: ifFunc},
		Function{Name: "IFS", MinArgs: 2, MaxArgs: 254, Lazy: ifs},
		Function{Name: "CHOOSE", MinArgs: 2, MaxArgs: 255, Lazy: choose},
		Function{Name: "IFERROR", MinArgs: 2, MaxArgs: 2, Lazy: ifError(false)},
		Function{Name: "IFNA", MinArgs: 2, MaxArgs: 2, Lazy: ifError(true)},
		Function{Name: "AND", MinArgs: 1, MaxArgs: 255, Params: over, Eval: logical(false)},
		Function{Name: "OR", MinArgs: 1, MaxArgs: 255, Params: over, Eval: logical(true)},
		Function{Name: "NOT", MinArgs: 1, MaxArgs: 1, Eval: not},
		Function{Name: "ISERROR", MinArgs: 1, MaxArgs: 1, HandlesErrors: true, Eval: isError},
	)
}

// branch evaluates an argument that is a possible result. One left empty or
// not there gives the fallback.
func (c *Call) branch(args []Node, i int, fallback Value) Value {
	if i >= len(args) {
		return fallback
	}
	v := c.Eval(args[i])
	if v.missing {
		return NumberValue(0)
	}
	return v
}

func ifFunc(c *Call, args []Node) Value {
	cond := c.operand(c.Eval(args[0]))
	if cond.kind == KindArray {
		return c.Lift(func(v []Value) Value {
			b, code := ToBool(v[0])
			switch {
			case code != 0:
				return ErrorValue(code)
			case b:
				return v[1]
			}
			return v[2]
		}, cond, c.branch(args, 1, Value{}), c.branch(args, 2, BoolValue(false)))
	}
	b, code := ToBool(cond)
	switch {
	case code != 0:
		return ErrorValue(code)
	case b:
		return c.branch(args, 1, Value{})
	}
	return c.branch(args, 2, BoolValue(false))
}

func ifs(c *Call, args []Node) Value {
	if len(args)%2 != 0 {
		return ErrorValue(ErrorValueError)
	}
	for i := 0; i < len(args); i += 2 {
		cond := c.operand(c.Eval(args[i]))
		if cond.kind == KindArray {
			rest := []Value{cond, c.branch(args, i+1, Value{})}
			for j := i + 2; j < len(args); j++ {
				rest = append(rest, c.Eval(args[j]))
			}
			return c.Lift(func(v []Value) Value {
				for k := 0; k < len(v); k += 2 {
					b, code := ToBool(v[k])
					if code != 0 {
						return ErrorValue(code)
					}
					if b {
						return v[k+1]
					}
				}
				return ErrorValue(ErrorNA)
			}, rest...)
		}
		b, code := ToBool(cond)
		if code != 0 {
			return ErrorValue(code)
		}
		if b {
			return c.branch(args, i+1, Value{})
		}
	}
	return ErrorValue(ErrorNA)
}

func choose(c *Call, args []Node) Value {
	index := c.operand(c.Eval(args[0]))
	pick := func(v Value) (int, ErrorCode) {
		f, code := c.Number(v)
		if code != 0 {
			return 0, code
		}
		if f < 1 || f >= float64(len(args)) {
			return 0, ErrorValueError
		}
		return int(f), 0
	}
	if index.kind == KindArray {
		values := []Value{index}
		for i := 1; i < len(args); i++ {
			values = append(values, c.branch(args, i, Value{}))
		}
		return c.Lift(func(v []Value) Value {
			i, code := pick(v[0])
			if code != 0 {
				return ErrorValue(code)
			}
			return v[i]
		}, values...)
	}
	i, code := pick(index)
	if code != 0 {
		return ErrorValue(code)
	}
	return c.branch(args, i, Value{})
}

// ifError builds IFERROR, and IFNA when only #N/A counts.
func ifError(onlyNA bool) func(*Call, []Node) Value {
	failed := func(v Value) bool {
		return v.kind == KindError && (!onlyNA || v.code == ErrorNA)
	}
	return func(c *Call, args []Node) Value {
		v := c.Eval(args[0])
		x := c.operand(v)
		if a := x.Array(); a != nil {
			for _, e := range a.data {
				if failed(e) {
					return c.Lift(func(v []Value) Value {
						if failed(v[0]) {
							return v[1]
						}
						return v[0]
					}, x, c.branch(args, 1, Value{}))
				}
			}
			return x
		}
		if failed(x) {
			return c.branch(args, 1, Value{})
		}
		return v
	}
}

// logical builds AND and OR. Blanks are skipped, and so is text, except that
// an argument of its own reading TRUE or FALSE counts; with no logical value
// at all the result is #VALUE!.
func logical(or bool) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		result, seen := !or, false
		var failed ErrorCode
		add := func(b bool) {
			seen = true
			if or {
				result = result || b
			} else {
				result = result && b
			}
		}
		for _, a := range args {
			if a.kind == KindReference || a.kind == KindArray {
				c.Each(a, func(v Value) bool {
					switch v.kind {
					case KindNumber, KindBool:
						add(v.Bool())
					case KindError:
						failed = v.code
					}
					return failed == 0
				})
			} else if b, code := ToBool(a); code == 0 {
				add(b)
			} else if a.kind != KindText {
				failed = code
			}
			if failed != 0 {
				return ErrorValue(failed)
			}
		}
		if !seen {
			return ErrorValue(ErrorValueError)
		}
		return BoolValue(result)
	}
}

func not(_ *Call, args []Value) Value {
	b, code := ToBool(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	return BoolValue(!b)
}

func isError(_ *Call, args []Value) Value { return BoolValue(args[0].kind == KindError) }
