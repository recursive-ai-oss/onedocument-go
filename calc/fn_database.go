package calc

import (
	"math"
	"strings"
)

// The database functions work on a range whose first row names its columns.
// Of the records below it they take those that meet a criteria range: a row of
// column names over rows of conditions, where the conditions of one row must
// all hold and any one row is enough.
//
// A condition under a heading that names no column is a computed one: a
// formula written for the first record, whose relative references move down
// with each record. It needs a [FormulaResolver]; without one the value of the
// cell counts for every record.

func init() {
	for name, f := range map[string]func(c *Call, found []Value) Value{
		"DSUM":     dsum,
		"DPRODUCT": dproduct,
		"DMAX":     dextreme(1),
		"DMIN":     dextreme(-1),
		"DAVERAGE": daverage,
		"DCOUNT":   dcount,
		"DCOUNTA":  dcountA,
		"DGET":     dget,
		"DVAR":     dvariance(1, false),
		"DVARP":    dvariance(0, false),
		"DSTDEV":   dvariance(1, true),
		"DSTDEVP":  dvariance(0, true),
	} {
		// Only the counting functions can do without a field.
		counting := name == "DCOUNT" || name == "DCOUNTA"
		register(Function{Name: name, MinArgs: 3, MaxArgs: 3, Params: []ArgKind{ArgAny, ArgScalar, ArgAny}, HandlesErrors: true,
			Eval: func(c *Call, args []Value) Value {
				return c.database(args, counting, f)
			}})
	}
}

// databaseTable reads an argument that must be a block of cells or an array, and
// reports where it starts.
func (c *Call) databaseTable(v Value) (a *Array, at Area, code ErrorCode) {
	switch v.kind {
	case KindReference:
		if areas := v.Areas(); len(areas) == 1 {
			at = areas[0]
			v = c.Value(v)
			if a = v.Array(); a == nil {
				a = &Array{rows: 1, cols: 1, data: []Value{v}}
			}
			return a, at, 0
		}
	case KindArray:
		return v.Array(), at, 0
	case KindError:
		return nil, at, v.code
	}
	return nil, at, ErrorValueError
}

// database finds the values of the field in the records that meet the
// criteria and hands them to the function.
func (c *Call) database(args []Value, counting bool, f func(c *Call, found []Value) Value) Value {
	data, _, code := c.databaseTable(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	criteria, place, code := c.databaseTable(args[2])
	if code != 0 {
		return ErrorValue(code)
	}
	// A field is a column's name or its number; DCOUNT and DCOUNTA can count
	// records without one.
	field := -1
	switch v := args[1]; {
	case v.missing:
		if !counting {
			return ErrorValue(ErrorValueError)
		}
	case v.kind == KindError:
		return v
	case v.kind == KindText:
		if field = c.columnNamed(data, v.str); field < 0 {
			return ErrorValue(ErrorValueError)
		}
	default:
		n := math.Trunc(v.num)
		if !(n >= 1 && n <= float64(data.cols)) {
			return ErrorValue(ErrorValueError)
		}
		field = int(n) - 1
	}
	if criteria.rows < 2 || data.rows < 2 {
		return ErrorValue(ErrorValueError)
	}
	rows := c.databaseConditions(data, criteria, place)
	var found []Value
	for record := 1; record < data.rows; record++ {
		if !c.meetsCriteria(data, record, rows) {
			continue
		}
		// Without a field each record counts as a number.
		v := NumberValue(1)
		if field >= 0 {
			v = data.data[record*data.cols+field]
		}
		found = append(found, v)
	}
	return f(c, found)
}

func (c *Call) columnNamed(data *Array, name string) int {
	for i, v := range data.data[:data.cols] {
		if text, code := c.Text(v); code == 0 && v.kind != KindBlank && strings.EqualFold(text, name) {
			return i
		}
	}
	return -1
}

// dbCondition is one cell of a criteria range: a criterion on a column, or a
// computed condition.
type dbCondition struct {
	column  int // -1 for a computed condition
	cr      criterion
	formula *Formula
	at      Cell  // where the formula stands
	value   Value // the cell's value, when there is no formula
}

func (c *Call) databaseConditions(data, criteria *Array, place Area) [][]dbCondition {
	formulas, _ := c.Resolver().(FormulaResolver)
	if place.Book != "" {
		formulas = nil
	}
	rows := make([][]dbCondition, criteria.rows-1)
	for col := range criteria.cols {
		heading := criteria.data[col]
		column := -1
		if name, code := c.Text(heading); code == 0 && heading.kind != KindBlank {
			column = c.columnNamed(data, name)
		}
		for row := range rows {
			c.Step(1)
			v := criteria.data[(row+1)*criteria.cols+col]
			cond := dbCondition{column: column, value: v}
			if column < 0 && formulas != nil && place.Row1 > 0 {
				at := Cell{Sheet: place.Sheet, Row: place.Row1 + row + 1, Column: place.Column1 + col}
				if text, ok := formulas.Formula(at); ok {
					if f, err := Parse(text); err == nil {
						cond.formula, cond.at = f, at
					}
				}
			}
			// A blank cell sets no condition.
			if v.kind == KindBlank && cond.formula == nil {
				continue
			}
			if column >= 0 {
				cond.cr = c.databaseCriterion(v)
			}
			rows[row] = append(rows[row], cond)
		}
	}
	return rows
}

// meets reports whether a record meets one of the rows of conditions.
func (c *Call) meetsCriteria(data *Array, record int, rows [][]dbCondition) bool {
next:
	for _, row := range rows {
		c.Step(1)
		for i := range row {
			cond := &row[i]
			switch {
			case cond.column >= 0:
				if !cond.cr.matches(c, data.data[record*data.cols+cond.column]) {
					continue next
				}
			default:
				v := cond.value
				if cond.formula != nil {
					v = c.computed(cond, record-1)
				}
				if v.kind != KindBool && v.kind != KindNumber || v.num == 0 {
					continue next
				}
			}
		}
		return true
	}
	return false
}

// computed evaluates a computed condition for the record that many rows below
// the first.
func (c *Call) computed(cond *dbCondition, down int) Value {
	if c.recursion >= c.e.maxRecur {
		return ErrorValue(ErrorNum)
	}
	root := cond.formula.Shift(down, 0).Root
	at, env := c.at, c.env
	c.at, c.env = cond.at, nil
	c.recursion++
	v := c.element(c.eval(root))
	c.recursion--
	c.at, c.env = at, env
	return v
}

// numbersOf picks the numbers among the values found; an error among them is
// the result.
func numbersOf(found []Value) (list []float64, code ErrorCode) {
	for _, v := range found {
		switch v.kind {
		case KindNumber:
			list = append(list, v.num)
		case KindError:
			return nil, v.code
		}
	}
	return list, 0
}

func dsum(_ *Call, found []Value) Value {
	list, code := numbersOf(found)
	if code != 0 {
		return ErrorValue(code)
	}
	sum := 0.0
	for _, f := range list {
		sum += f
	}
	return NumberValue(sum)
}

func dproduct(_ *Call, found []Value) Value {
	list, code := numbersOf(found)
	if code != 0 {
		return ErrorValue(code)
	}
	product := 0.0
	for i, f := range list {
		if i == 0 {
			product = 1
		}
		product *= f
	}
	return NumberValue(product)
}

func dextreme(sign float64) func(*Call, []Value) Value {
	return func(_ *Call, found []Value) Value {
		list, code := numbersOf(found)
		if code != 0 {
			return ErrorValue(code)
		}
		best := 0.0
		for i, f := range list {
			if i == 0 || f*sign > best*sign {
				best = f
			}
		}
		return NumberValue(best)
	}
}

func daverage(c *Call, found []Value) Value {
	list, code := numbersOf(found)
	switch {
	case code != 0:
		return ErrorValue(code)
	case len(list) == 0:
		return ErrorValue(ErrorDiv0)
	}
	return NumberValue(dsum(c, found).num / float64(len(list)))
}

func dvariance(less int, root bool) func(*Call, []Value) Value {
	return func(_ *Call, found []Value) Value {
		list, code := numbersOf(found)
		switch {
		case code != 0:
			return ErrorValue(code)
		case len(list) <= less:
			return ErrorValue(ErrorDiv0)
		}
		mean := 0.0
		for _, f := range list {
			mean += f
		}
		mean /= float64(len(list))
		sum := 0.0
		for _, f := range list {
			sum += float64((f - mean) * (f - mean))
		}
		v := sum / float64(len(list)-less)
		if root {
			v = math.Sqrt(v)
		}
		return NumberValue(v)
	}
}

func dcount(_ *Call, found []Value) Value {
	n := 0
	for _, v := range found {
		if v.kind == KindNumber {
			n++
		}
	}
	return NumberValue(float64(n))
}

func dcountA(_ *Call, found []Value) Value {
	n := 0
	for _, v := range found {
		if v.kind != KindBlank {
			n++
		}
	}
	return NumberValue(float64(n))
}

// dget is the one value found: none is #VALUE! and several are #NUM!.
func dget(_ *Call, found []Value) Value {
	switch {
	case len(found) > 1:
		return ErrorValue(ErrorNum)
	case len(found) == 0 || found[0].kind == KindBlank:
		return ErrorValue(ErrorValueError)
	}
	return found[0]
}
