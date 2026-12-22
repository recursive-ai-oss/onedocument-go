package calc

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

func init() {
	register(
		Function{Name: "INDEX", MinArgs: 2, MaxArgs: 4, Params: []ArgKind{ArgAny, ArgScalar}, Eval: index},
		Function{Name: "MATCH", MinArgs: 2, MaxArgs: 3, Params: []ArgKind{ArgScalar, ArgArray, ArgScalar}, Eval: match},
		Function{Name: "ROWS", MinArgs: 1, MaxArgs: 1, Params: []ArgKind{ArgAny}, Eval: dimension(false)},
		Function{Name: "COLUMNS", MinArgs: 1, MaxArgs: 1, Params: []ArgKind{ArgAny}, Eval: dimension(true)},
	)
}

// integer reads an optional argument as a whole number.
func (c *Call) integer(args []Value, i int, fallback float64) (float64, ErrorCode) {
	if i >= len(args) || args[i].missing {
		return fallback, 0
	}
	f, code := c.Number(args[i])
	return math.Trunc(f), code
}

func dimension(columns bool) func(*Call, []Value) Value {
	return func(_ *Call, args []Value) Value {
		n := 1
		switch v := args[0]; v.kind {
		case KindError:
			return v
		case KindArray:
			n = v.Array().rows
			if columns {
				n = v.Array().cols
			}
		case KindReference:
			areas := v.Areas()
			if len(areas) != 1 {
				return ErrorValue(ErrorRef)
			}
			n = areas[0].Rows()
			if columns {
				n = areas[0].Cols()
			}
		}
		return NumberValue(float64(n))
	}
}

// index is INDEX(source, row, column, area). On a reference it returns a
// reference, so INDEX(A:A,2):A9 is a range.
func index(c *Call, args []Value) Value {
	src := args[0]
	if src.kind == KindError {
		return src
	}
	row, code := c.integer(args, 1, 0)
	if code != 0 {
		return ErrorValue(code)
	}
	col, code := c.integer(args, 2, 0)
	if code != 0 {
		return ErrorValue(code)
	}
	which, code := c.integer(args, 3, 1)
	if code != 0 {
		return ErrorValue(code)
	}
	var rows, cols int
	var area Area
	switch src.kind {
	case KindReference:
		areas := src.Areas()
		if which < 1 {
			return ErrorValue(ErrorValueError)
		}
		if which > float64(len(areas)) {
			return ErrorValue(ErrorRef)
		}
		area = areas[int(which)-1]
		rows, cols = area.Rows(), area.Cols()
	case KindArray:
		rows, cols = src.Array().rows, src.Array().cols
	default:
		rows, cols = 1, 1
	}
	// With one row, a single index picks the column.
	if len(args) == 2 && rows == 1 && cols > 1 {
		row, col = 1, row
	}
	// A block of rows and columns needs both indexes when it is a reference.
	if len(args) == 2 && src.kind == KindReference && rows > 1 && cols > 1 {
		return ErrorValue(ErrorRef)
	}
	if row < 0 || col < 0 || which < 1 {
		return ErrorValue(ErrorValueError)
	}
	if row > float64(rows) || col > float64(cols) {
		return ErrorValue(ErrorRef)
	}
	r, k := int(row), int(col)
	switch src.kind {
	case KindReference:
		if r > 0 {
			area.Row1 += r - 1
			area.Row2 = area.Row1
		}
		if k > 0 {
			area.Col1 += k - 1
			area.Col2 = area.Col1
		}
		return ReferenceValue(area)
	case KindArray:
		a := src.Array()
		switch {
		case r > 0 && k > 0:
			return a.data[(r-1)*cols+k-1]
		case r == 0 && k == 0:
			return src
		case r > 0:
			return ArrayValue(&Array{rows: 1, cols: cols, data: a.data[(r-1)*cols : r*cols]})
		}
		out := c.NewArray(rows, 1)
		for i := range rows {
			out.data[i] = a.data[i*cols+k-1]
		}
		return ArrayValue(out)
	}
	return src
}

// match is MATCH(value, list, type). Type 0 finds the first equal value and
// reads wildcards in text; type 1 searches an ascending list by halving, so
// on unsorted data it answers whatever the probes lead to; type -1 wants a
// descending list.
func match(c *Call, args []Value) Value {
	want := args[0]
	kind := 1.0
	if len(args) > 2 {
		var code ErrorCode
		if args[2].missing {
			kind = 0
		} else if kind, code = c.Number(args[2]); code != 0 {
			return ErrorValue(code)
		}
	}
	if want.kind == KindBlank {
		want = NumberValue(0)
	}
	list := args[1]
	var data []Value
	if a := list.Array(); a != nil {
		if a.rows > 1 && a.cols > 1 {
			return ErrorValue(ErrorNA)
		}
		data = a.data
	} else {
		data = []Value{list}
	}
	found := -1
	if kind == 0 {
		wild := want.kind == KindText && strings.ContainsAny(want.str, "*?~")
		for i, v := range data {
			c.Step(1)
			if v.kind != want.kind {
				continue
			}
			if wild && matchWildcard(c, want.str, v.str) || !wild && Compare(v, want) == 0 {
				found = i
				break
			}
		}
	} else if kind > 0 {
		found = searchAscending(c, data, want)
	} else {
		// Descending lists are read from the start, up to the first value
		// that is smaller than the one wanted.
		for i, v := range data {
			c.Step(1)
			if v.kind != want.kind {
				continue
			}
			order := Compare(v, want)
			if order < 0 {
				break
			}
			found = i
			if order == 0 {
				break
			}
		}
	}
	if found < 0 {
		return ErrorValue(ErrorNA)
	}
	return NumberValue(float64(found + 1))
}

// matchWildcard reports whether s matches the pattern: '*' stands for any
// text, '?' for one character, and '~' makes the next character literal.
// Case is ignored.
func matchWildcard(c *Call, pattern, s string) bool {
	star, resume := -1, 0
	p, i := 0, 0
	for i < len(s) {
		c.Step(1)
		r, n := utf8.DecodeRuneInString(s[i:])
		if p < len(pattern) {
			q, m := utf8.DecodeRuneInString(pattern[p:])
			switch {
			case q == '*':
				star, resume = p+m, i
				p += m
				continue
			case q == '~' && p+m < len(pattern):
				e, k := utf8.DecodeRuneInString(pattern[p+m:])
				if unicode.ToLower(e) == unicode.ToLower(r) {
					p += m + k
					i += n
					continue
				}
			case q == '?' || unicode.ToLower(q) == unicode.ToLower(r):
				p += m
				i += n
				continue
			}
		}
		if star < 0 {
			return false
		}
		_, k := utf8.DecodeRuneInString(s[resume:])
		resume += k
		p, i = star, resume
	}
	return strings.TrimLeft(pattern[p:], "*") == ""
}

// searchAscending returns the index of the last value not above want, or -1.
// An equal value met by a probe ends the search at the last of its run.
func searchAscending(c *Call, data []Value, want Value) int {
	found := -1
	lo, hi := 0, len(data)-1
	for lo <= hi {
		mid := int(uint(lo+hi) >> 1)
		// Values of another type are stepped over towards the end.
		i := mid
		for i <= hi && data[i].kind != want.kind {
			c.Step(1)
			i++
		}
		if i > hi {
			hi = mid - 1
			continue
		}
		c.Step(1)
		switch order := Compare(data[i], want); {
		case order == 0:
			for i+1 < len(data) && data[i+1].kind == want.kind && Compare(data[i+1], want) == 0 {
				c.Step(1)
				i++
			}
			return i
		case order < 0:
			found, lo = i, mid+1
		default:
			hi = mid - 1
		}
	}
	return found
}
