package calc

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
)

func (c *Call) unary(n *UnaryNode) Value {
	x := c.eval(n.X)
	switch n.Op {
	case OpImplicit:
		return c.intersect(x)
	case OpSpill:
		return c.spill(x)
	}
	x = c.operand(x)
	if a := x.Array(); a != nil {
		out := c.NewArray(a.rows, a.cols)
		for i, v := range a.data {
			out.data[i] = c.unaryScalar(n.Op, v)
		}
		return ArrayValue(out)
	}
	return c.unaryScalar(n.Op, x)
}

func (c *Call) unaryScalar(op Op, x Value) Value {
	// Unary plus changes nothing, not even text.
	if op == OpPlus || x.kind == KindError {
		return x
	}
	f, code := c.Number(x)
	if code != 0 {
		return ErrorValue(code)
	}
	if op == OpPercent {
		return NumberValue(f / 100)
	}
	return NumberValue(-f)
}

func (c *Call) spill(x Value) Value {
	if x.kind == KindError {
		return x
	}
	areas := x.Areas()
	if len(areas) != 1 || areas[0].Row1 != areas[0].Row2 || areas[0].Column1 != areas[0].Column2 || c.e.spills == nil || areas[0].Book != "" {
		return ErrorValue(ErrorRef)
	}
	at := areas[0]
	if c.e.observer != nil {
		c.e.observer.Read(c.at, at)
	}
	a, ok := c.e.spills.Spill(Cell{Sheet: at.Sheet, Row: at.Row1, Column: at.Column1})
	if !ok {
		return ErrorValue(ErrorRef)
	}
	return ReferenceValue(a)
}

// Number converts a scalar to a number as an operator does; see [ToNumber].
func (c *Call) Number(v Value) (float64, ErrorCode) {
	if v.kind == KindText {
		return ToNumber(v, c.NumberContext())
	}
	return ToNumber(v, NumberContext{})
}

func (c *Call) binary(n *BinaryNode) Value {
	x := c.eval(n.X)
	y := c.eval(n.Y)
	switch n.Op {
	case OpRange, OpIntersect, OpUnion:
		return c.referenceOp(n.Op, x, y)
	}
	return c.arithmetic(n.Op, x, y, false)
}

func (c *Call) referenceOp(op Op, x, y Value) Value {
	if x.kind == KindError {
		return x
	}
	if y.kind == KindError {
		return y
	}
	a, b := x.Areas(), y.Areas()
	if a == nil || b == nil {
		return ErrorValue(ErrorValueError)
	}
	switch op {
	case OpUnion:
		c.step(len(a) + len(b))
		// A union holds the areas of one sheet.
		for _, list := range [][]Area{a, b} {
			for _, r := range list {
				if !strings.EqualFold(r.Sheet, a[0].Sheet) || r.Book != a[0].Book {
					return ErrorValue(ErrorValueError)
				}
			}
		}
		return ReferenceValue(append(append(make([]Area, 0, len(a)+len(b)), a...), b...)...)
	case OpRange:
		out := a[0]
		for _, list := range [][]Area{a, b} {
			for _, r := range list {
				if r.Sheet != out.Sheet || r.Book != out.Book {
					return ErrorValue(ErrorValueError)
				}
				out.Row1, out.Column1 = min(out.Row1, r.Row1), min(out.Column1, r.Column1)
				out.Row2, out.Column2 = max(out.Row2, r.Row2), max(out.Column2, r.Column2)
			}
		}
		return ReferenceValue(out)
	}
	var out []Area
	for _, r := range a {
		for _, s := range b {
			c.step(1)
			if r.Sheet != s.Sheet || r.Book != s.Book {
				return ErrorValue(ErrorValueError)
			}
			r2 := r
			r2.Row1, r2.Column1 = max(r.Row1, s.Row1), max(r.Column1, s.Column1)
			r2.Row2, r2.Column2 = min(r.Row2, s.Row2), min(r.Column2, s.Column2)
			if r2.Row1 <= r2.Row2 && r2.Column1 <= r2.Column2 {
				out = append(out, r2)
			}
		}
	}
	if out == nil {
		return ErrorValue(ErrorNull)
	}
	return ReferenceValue(out...)
}

// arithmetic applies an arithmetic, text or comparison operator, element by
// element over arrays.
func (c *Call) arithmetic(op Op, x, y Value, outermost bool) Value {
	x, y = c.operand(x), c.operand(y)
	a, b := x.Array(), y.Array()
	if a == nil && b == nil {
		return c.scalarOp(op, x, y, outermost)
	}
	rows, cols := 1, 1
	if a != nil {
		rows, cols = a.rows, a.cols
	}
	if b != nil {
		rows, cols = max(rows, b.rows), max(cols, b.cols)
	}
	out := c.NewArray(rows, cols)
	for r := range rows {
		for k := range cols {
			p, q := x, y
			if a != nil {
				p = a.broadcast(r, k)
			}
			if b != nil {
				q = b.broadcast(r, k)
			}
			out.data[r*cols+k] = c.scalarOp(op, p, q, outermost)
		}
	}
	return ArrayValue(out)
}

func (c *Call) scalarOp(op Op, x, y Value, outermost bool) Value {
	if x.kind == KindError {
		return x
	}
	if x.kind == KindLambda || y.kind == KindLambda {
		return ErrorValue(ErrorValueError)
	}
	// Arithmetic converts the left operand before it looks at the right one,
	// so "a"+#N/A is #VALUE!.
	switch op {
	case OpAdd, OpSub, OpMul, OpDiv, OpPow:
		if _, code := c.Number(x); code != 0 {
			return ErrorValue(code)
		}
	}
	if y.kind == KindError {
		return y
	}
	switch op {
	case OpEq:
		return BoolValue(Compare(x, y) == 0)
	case OpNe:
		return BoolValue(Compare(x, y) != 0)
	case OpLt:
		return BoolValue(Compare(x, y) < 0)
	case OpLe:
		return BoolValue(Compare(x, y) <= 0)
	case OpGt:
		return BoolValue(Compare(x, y) > 0)
	case OpGe:
		return BoolValue(Compare(x, y) >= 0)
	case OpConcat:
		s, code := c.Text(x)
		if code != 0 {
			return ErrorValue(code)
		}
		t, code := c.Text(y)
		if code != 0 {
			return ErrorValue(code)
		}
		// The operator cuts a result too long for a cell off, as Excel does.
		c.step((len(s) + len(t)) / 64)
		return TextValue(cutText(s + t))
	}
	a, code := c.Number(x)
	if code != 0 {
		return ErrorValue(code)
	}
	b, code := c.Number(y)
	if code != 0 {
		return ErrorValue(code)
	}
	switch op {
	case OpAdd:
		r := a + b
		if outermost {
			r = snap(a, b, r)
		}
		return NumberValue(r)
	case OpSub:
		r := a - b
		if outermost {
			r = snap(a, b, r)
		}
		return NumberValue(r)
	case OpMul:
		return NumberValue(float64(a * b))
	case OpDiv:
		if b == 0 {
			return ErrorValue(ErrorDiv0)
		}
		return NumberValue(a / b)
	case OpPow:
		return raise(a, b)
	}
	return ErrorValue(ErrorValueError)
}

// text returns s, or #VALUE! when it is longer than a cell can hold.
func (c *Call) text(s string) Value {
	c.step(len(s) / 64)
	if len(s) > MaxTextLength && textLen(s) > MaxTextLength {
		return ErrorValue(ErrorValueError)
	}
	return TextValue(s)
}

// cutText returns as much of s as a cell can hold, without splitting a
// character.
func cutText(s string) string {
	if len(s) <= MaxTextLength {
		return s
	}
	units := 0
	for i, r := range s {
		if units += utf16.RuneLen(r); units > MaxTextLength {
			return s[:i]
		}
	}
	return s
}

// raise raises a to the power b as the ^ operator does: 0^0 is #NUM!, 0 to a
// negative power is #DIV/0!, and a negative number has a root only for
// exponents such as 1/3.
func raise(a, b float64) Value {
	switch {
	case a == 0:
		if b == 0 {
			return ErrorValue(ErrorNum)
		}
		if b < 0 {
			return ErrorValue(ErrorDiv0)
		}
		return NumberValue(0)
	case a < 0:
		if b == math.Trunc(b) {
			if math.Abs(b) >= 1<<32 {
				return ErrorValue(ErrorNum)
			}
			break
		}
		// Excel reads 1/b at 15 digits: it takes the root when that is an
		// odd whole number.
		n, _ := strconv.ParseFloat(strconv.FormatFloat(1/b, 'g', 15, 64), 64)
		if math.Trunc(n) != n || math.Mod(n, 2) == 0 {
			return ErrorValue(ErrorNum)
		}
		return NumberValue(-math.Pow(-a, b))
	}
	return NumberValue(math.Pow(a, b))
}

// table resolves a structured reference.
func (c *Call) table(n *TableNode) Value {
	if c.e.tables == nil || n.Sheet.Book != "" {
		return ErrorValue(ErrorRef)
	}
	t, ok := c.e.tables.Table(c.at, n.Table)
	if !ok {
		return ErrorValue(ErrorRef)
	}
	a := t.Range
	data1, data2 := a.Row1+t.HeaderRows, a.Row2-t.TotalsRows
	first, last := MaxRows+1, 0
	add := func(r1, r2 int) {
		if r1 <= r2 {
			first, last = min(first, r1), max(last, r2)
		}
	}
	items := n.Items
	if items == 0 {
		items = TableData
	}
	if items&TableAll != 0 {
		add(a.Row1, a.Row2)
	}
	if items&TableHeaders != 0 {
		add(a.Row1, data1-1)
	}
	if items&TableData != 0 {
		add(data1, data2)
	}
	if items&TableTotals != 0 {
		add(data2+1, a.Row2)
	}
	if items&TableThisRow != 0 {
		if c.at.Sheet != a.Sheet || c.at.Row < data1 || c.at.Row > data2 {
			return ErrorValue(ErrorValueError)
		}
		add(c.at.Row, c.at.Row)
	}
	if last == 0 {
		return ErrorValue(ErrorRef)
	}
	if n.First != "" {
		column := func(name string) int {
			for i, col := range t.Columns {
				if strings.EqualFold(col, name) {
					return a.Column1 + i
				}
			}
			return 0
		}
		c1 := column(n.First)
		c2 := c1
		if n.Last != "" {
			c2 = column(n.Last)
		}
		if c1 == 0 || c2 == 0 {
			return ErrorValue(ErrorRef)
		}
		a.Column1, a.Column2 = min(c1, c2), max(c1, c2)
	}
	a.Row1, a.Row2 = first, last
	return ReferenceValue(a)
}
