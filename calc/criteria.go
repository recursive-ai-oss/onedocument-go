package calc

import (
	"context"
	"strings"
)

// Criteria are the conditions of COUNTIF, SUMIFS and their relatives, and of
// the cells of a database function's criteria range: a value to look for, or
// text such as ">=10", "<>north" or "b?k*".

type criterionOp uint8

const (
	opEqual criterionOp = iota
	opNotEqual
	opLess
	opLessOrEqual
	opGreater
	opGreaterOrEqual
)

// criterion is one parsed condition.
type criterion struct {
	op criterionOp
	// want is the operand: a number, logical value, error or text. An
	// operator with nothing after it has empty text.
	want Value
	// blankOnly is set by "=" alone, which does not match empty text.
	blankOnly bool
}

// criterion reads a condition of the *IF and *IFS functions. A value that is
// not text is looked for as it is, and a blank counts as 0. Text may start
// with a comparison operator; what follows is read as a number (which dates,
// times and percentages are), a logical value, an error value or text.
func (c *Call) criterion(v Value) criterion {
	switch v.kind {
	case KindBlank:
		return criterion{want: NumberValue(0)}
	case KindText:
	default:
		return criterion{want: v}
	}
	op, rest, written := cutOperator(v.str)
	cr := criterion{op: op, want: TextValue(rest)}
	if rest == "" {
		cr.blankOnly = written && op == opEqual
		return cr
	}
	if f, ok := ParseNumber(rest, c.NumberContext()); ok {
		cr.want = NumberValue(f)
	} else if strings.EqualFold(rest, "TRUE") {
		cr.want = BoolValue(true)
	} else if strings.EqualFold(rest, "FALSE") {
		cr.want = BoolValue(false)
	} else if rest[0] == '#' {
		for code := ErrorNull; int(code) < len(errorNames); code++ {
			if strings.EqualFold(rest, errorNames[code]) {
				cr.want = ErrorValue(code)
				break
			}
		}
	}
	return cr
}

// databaseCriterion reads a cell of a criteria range, as DSUM and the other
// database functions do. It differs from criterion in one way: text without
// an operator matches every text that begins with it. A blank cell of a
// criteria range sets no condition, so the caller must skip it.
func (c *Call) databaseCriterion(v Value) criterion {
	cr := c.criterion(v)
	if v.kind == KindText && cr.want.kind == KindText && cr.want.str != "" {
		if _, _, written := cutOperator(v.str); !written {
			s := cr.want.str
			// An odd number of trailing tildes would make the added
			// asterisk literal.
			if (len(s)-len(strings.TrimRight(s, "~")))%2 == 1 {
				s += "~"
			}
			cr.want = TextValue(s + "*")
		}
	}
	return cr
}

// cutOperator splits the comparison operator from the start of a criterion and
// reports whether one was written.
func cutOperator(s string) (op criterionOp, rest string, written bool) {
	for _, p := range [...]struct {
		text string
		op   criterionOp
	}{{"<>", opNotEqual}, {"<=", opLessOrEqual}, {">=", opGreaterOrEqual}, {"<", opLess}, {">", opGreater}, {"=", opEqual}} {
		if after, ok := strings.CutPrefix(s, p.text); ok {
			return p.op, after, true
		}
	}
	return opEqual, s, false
}

// matches reports whether the value of a cell satisfies the criterion. It
// counts its work, so it must not be called while a resolver is visiting
// cells.
func (cr *criterion) matches(c *Call, v Value) bool {
	switch cr.op {
	case opEqual:
		return cr.equals(c, v)
	case opNotEqual:
		// Text that reads as a number counts as that number when it is looked
		// for, but not when the number is ruled out.
		return cr.want.kind == KindNumber && v.kind == KindText || !cr.equals(c, v)
	}
	// An order holds only between values of one type, and no value is before or
	// after nothing: ">" alone matches no cell.
	if v.kind != cr.want.kind || cr.want.kind == KindText && cr.want.str == "" {
		return false
	}
	var order int
	switch v.kind {
	case KindNumber, KindBool:
		order = compareNumbers(v.num, cr.want.num)
	case KindText:
		order = compareText(v.str, cr.want.str)
	default:
		return false
	}
	switch cr.op {
	case opLess:
		return order < 0
	case opLessOrEqual:
		return order <= 0
	case opGreater:
		return order > 0
	}
	return order >= 0
}

func (cr *criterion) equals(c *Call, v Value) bool {
	switch cr.want.kind {
	case KindNumber:
		// Text that reads as the number counts as well.
		f := v.num
		switch v.kind {
		case KindNumber:
		case KindText:
			var ok bool
			if f, ok = ParseNumber(v.str, c.NumberContext()); !ok {
				return false
			}
		default:
			return false
		}
		return compareNumbers(f, cr.want.num) == 0
	case KindBool:
		return v.kind == KindBool && v.num == cr.want.num
	case KindError:
		return v.kind == KindError && v.code == cr.want.code
	}
	if cr.want.str == "" {
		// "<>" alone is the opposite of "=": every cell that is not blank.
		if cr.blankOnly || cr.op == opNotEqual {
			return v.kind == KindBlank
		}
		return v.kind == KindBlank || v.kind == KindText && v.str == ""
	}
	if v.kind != KindText {
		return false
	}
	// Text with neither wildcard is looked for as it is written, its tildes
	// included, as Excel does.
	if strings.IndexByte(cr.want.str, '*') < 0 && strings.IndexByte(cr.want.str, '?') < 0 {
		return strings.EqualFold(cr.want.str, v.str)
	}
	return matchWildcard(c, cr.want.str, v.str)
}

// Criteria is a condition as the criteria arguments of COUNTIF, SUMIFS and
// their relatives write it: a value to look for, or text such as ">=10",
// "<>north" or "b?k*". Make one with [ParseCriteria]; it is safe for concurrent
// use. The zero Criteria matches nothing.
type Criteria struct {
	e  *Evaluator
	cr criterion
}

// ParseCriteria reads a condition. A value that is not text is looked for as
// it is, and a blank counts as 0. The options say how numbers and dates
// written in the text are read, as for [NewEvaluator]: [WithClock], [WithDate1904] and
// [WithLocale].
func ParseCriteria(v Value, opts ...EvalOption) Criteria {
	e := NewEvaluator(nil, opts...)
	c := &Call{e: e, ctx: context.Background()}
	return Criteria{e: e, cr: c.criterion(v)}
}

// Matches reports whether a cell of this value satisfies the condition. A
// wildcard pattern that would take more work than [DefaultMaxSteps] on a text
// does not match it.
func (k Criteria) Matches(v Value) (matched bool) {
	if k.e == nil {
		return false
	}
	c := &Call{e: k.e, ctx: context.Background()}
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(abort); !ok {
				panic(r)
			}
			matched = false
		}
	}()
	return k.cr.matches(c, v)
}
