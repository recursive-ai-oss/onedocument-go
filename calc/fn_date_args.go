package calc

import (
	"math"
)

// The financial and date functions read their arguments from left to right and
// report the first that is wrong. They come in two kinds, as Excel's do: the
// older ones take a logical value as 1 or 0 and an empty argument as 0; those
// that began in the Analysis ToolPak refuse logical values, report #N/A for a
// required argument left empty, and do not accept a range of several cells.

// argReader reads arguments and keeps the first error.
type argReader struct {
	c      *Call
	args   []Value
	strict bool // an Analysis ToolPak function
	code   ErrorCode
}

func (r *argReader) fail(code ErrorCode) {
	if r.code == 0 {
		r.code = code
	}
}

// require reports #NUM! when a condition on the arguments does not hold.
func (r *argReader) require(ok bool) {
	if !ok {
		r.fail(ErrorNum)
	}
}

func (r *argReader) ok() bool { return r.code == 0 }

// num is argument i as a number; an argument not given is 0.
func (r *argReader) num(i int) float64 {
	if r.code != 0 {
		return 0
	}
	if i >= len(r.args) {
		if r.strict {
			r.fail(ErrorNA)
		}
		return 0
	}
	v := r.args[i]
	if r.strict {
		switch {
		case v.missing:
			r.fail(ErrorNA)
			return 0
		case v.kind == KindBool:
			r.fail(ErrorValueError)
			return 0
		}
	}
	f, code := r.c.Number(v)
	if code != 0 {
		r.fail(code)
	}
	return f
}

// opt is argument i, or def when it is not given. To the older functions an
// empty argument is given, and is 0.
func (r *argReader) opt(i int, def float64) float64 {
	if i >= len(r.args) || r.strict && r.args[i].missing {
		return def
	}
	return r.num(i)
}

// whole is argument i with its fraction cut off.
func (r *argReader) whole(i int) float64 { return math.Trunc(r.num(i)) }

// serial checks that f is a date and returns its day.
func (r *argReader) serial(f float64) int {
	if !(f >= 0 && f < float64(dateSystem(r.c.Date1904()).MaxDay()+1)) {
		r.fail(ErrorNum)
		return 0
	}
	return int(f)
}

// day is argument i as a date.
func (r *argReader) day(i int) int {
	f := r.num(i)
	if r.code != 0 {
		return 0
	}
	return r.serial(f)
}

func (r *argReader) value(f float64) Value {
	if r.code != 0 {
		return ErrorValue(r.code)
	}
	return NumberValue(f)
}

// classic registers one of the older functions of numbers. Its arguments are
// converted in order, so the first that cannot be is the error reported.
func classic(name string, minArgs, maxArgs int, fn func(r *argReader) float64) {
	register(Function{Name: name, MinArgs: minArgs, MaxArgs: maxArgs, HandlesErrors: true, Eval: func(c *Call, args []Value) Value {
		r := argReader{c: c, args: args}
		f := fn(&r)
		return r.value(f)
	}})
}

// toolPak registers an Analysis ToolPak function of numbers.
func toolPak(name string, minArgs, maxArgs int, fn func(r *argReader) float64) {
	register(Function{Name: name, MinArgs: minArgs, MaxArgs: maxArgs, Params: []ArgKind{ArgAny}, Eval: func(c *Call, args []Value) Value {
		return c.liftStrict(args, func(r *argReader) Value {
			f := fn(r)
			return r.value(f)
		})
	}})
}

// liftStrict applies fn element by element over array arguments. A range of
// more than one cell is #VALUE!: the ToolPak functions do not spread over one.
func (c *Call) liftStrict(args []Value, fn func(r *argReader) Value) Value {
	for _, a := range args {
		if areas := a.Areas(); len(areas) > 1 || len(areas) == 1 && (areas[0].Rows() > 1 || areas[0].Columns() > 1) {
			return ErrorValue(ErrorValueError)
		}
	}
	return c.Lift(func(one []Value) Value {
		return fn(&argReader{c: c, args: one, strict: true})
	}, args...)
}
