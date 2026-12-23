package calc

import (
	"math"
	"strconv"
	"strings"
)

// Functions that make, inspect or describe references.

// PivotItem picks one item of a pivot table field, as GETPIVOTDATA does with
// each pair of its later arguments.
type PivotItem struct {
	Field string
	Item  Value
}

// PivotResolver reads pivot tables, for GETPIVOTDATA. Without it the function
// is #REF!.
type PivotResolver interface {
	// PivotData returns the value the pivot table lying in table shows for
	// the data field, narrowed to the items. It returns false when there is
	// no pivot table there, a name is unknown or the combination is not
	// shown, which makes the result #REF!. The slice must not be kept.
	PivotData(at Cell, table Area, field string, items []PivotItem) (Value, bool)
}

func init() {
	ref := []ArgKind{ArgAny}
	register(
		Function{Name: "OFFSET", MinArgs: 3, MaxArgs: 5, Params: []ArgKind{ArgAny, ArgArray}, Volatile: true, Eval: offset},
		Function{Name: "INDIRECT", MinArgs: 1, MaxArgs: 2, Params: []ArgKind{ArgArray}, Volatile: true, Eval: indirect},
		Function{Name: "ADDRESS", MinArgs: 2, MaxArgs: 5, Eval: address},
		Function{Name: "ROW", MinArgs: 0, MaxArgs: 1, Params: ref, Eval: position(false)},
		Function{Name: "COLUMN", MinArgs: 0, MaxArgs: 1, Params: ref, Eval: position(true)},
		Function{Name: "AREAS", MinArgs: 1, MaxArgs: 1, Params: ref, Eval: areasOf},
		Function{Name: "HYPERLINK", MinArgs: 1, MaxArgs: 2, Eval: hyperlink},
		Function{Name: "TRANSPOSE", MinArgs: 1, MaxArgs: 1, Params: []ArgKind{ArgArray}, Eval: transpose},
		Function{Name: "GETPIVOTDATA", MinArgs: 2, MaxArgs: 254, Params: []ArgKind{ArgScalar, ArgAny, ArgScalar}, Eval: getPivotData},
	)
}

// refused gives an array of #VALUE! in the shape of the first argument that
// is an array of more than one value: a function that returns references
// cannot be applied element by element. A single-element array is unwrapped.
func (c *Call) refused(args []Value) (Value, bool) {
	for i, v := range args {
		a := v.Array()
		if a == nil {
			continue
		}
		if len(a.data) == 1 {
			args[i] = a.data[0]
			continue
		}
		out := c.NewArray(a.rows, a.cols)
		for j := range out.data {
			out.data[j] = ErrorValue(ErrorValueError)
		}
		return ArrayValue(out), true
	}
	return Value{}, false
}

// offset is OFFSET(reference, rows, columns, height, width).
func offset(c *Call, args []Value) Value {
	src := args[0]
	if src.kind == KindError {
		return src
	}
	areas := src.Areas()
	if len(areas) != 1 {
		return ErrorValue(ErrorValueError)
	}
	a := areas[0]
	if v, ok := c.refused(args[1:]); ok {
		return v
	}
	numbers := [4]float64{0, 0, float64(a.Rows()), float64(a.Columns())}
	for i, v := range args[1:] {
		if i >= 2 && v.missing {
			continue
		}
		f, code := c.Number(v)
		if code != 0 {
			return ErrorValue(code)
		}
		numbers[i] = math.Trunc(max(-1<<28, min(f, 1<<28)))
	}
	row, col := a.Row1+int(numbers[0]), a.Column1+int(numbers[1])
	height, width := int(numbers[2]), int(numbers[3])
	if height == 0 || width == 0 {
		return ErrorValue(ErrorRef)
	}
	if height < 0 {
		row, height = row+height+1, -height
	}
	if width < 0 {
		col, width = col+width+1, -width
	}
	if row < 1 || col < 1 || row+height-1 > MaxRows || col+width-1 > MaxColumns {
		return ErrorValue(ErrorRef)
	}
	a.Row1, a.Column1, a.Row2, a.Column2 = row, col, row+height-1, col+width-1
	return ReferenceValue(a)
}

// indirect is INDIRECT(text, a1): the reference the text spells, in A1
// notation or, when a1 is FALSE, R1C1. Only a reference, a name that stands
// for one or a structured reference is accepted.
func indirect(c *Call, args []Value) Value {
	if v, ok := c.refused(args); ok {
		return v
	}
	text, code := c.Text(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	a1 := true
	if len(args) > 1 {
		if a1, code = ToBool(args[1]); code != 0 {
			return ErrorValue(code)
		}
	}
	text = strings.TrimRight(text, " ")
	if text == "" || strings.HasPrefix(text, " ") || strings.HasPrefix(text, "=") || strings.HasPrefix(text, "{") {
		return ErrorValue(ErrorRef)
	}
	c.Step(len(text) / 8)
	var options []ParseOption
	if !a1 {
		options = append(options, R1C1(c.at))
	}
	f, err := Parse(text, options...)
	if err != nil {
		return ErrorValue(ErrorRef)
	}
	// The text spells references as they are, however far the formula that
	// computed it was copied.
	saved := c.shift
	c.shift = copyOffset{}
	defer func() { c.shift = saved }()
	var v Value
	switch n := f.Root.(type) {
	case *RefNode:
		v = c.reference(n)
	case *TableNode:
		v = c.table(n)
	case *NameNode:
		var ok bool
		if v, ok = c.definedName(n.Sheet, n.Name); !ok {
			return ErrorValue(ErrorRef)
		}
	case *UnaryNode:
		if n.Op != OpSpill {
			return ErrorValue(ErrorRef)
		}
		v = c.eval(n)
	default:
		return ErrorValue(ErrorRef)
	}
	if v.kind != KindReference {
		return ErrorValue(ErrorRef)
	}
	for _, a := range v.Areas() {
		if a.Book != "" {
			return ErrorValue(ErrorRef)
		}
	}
	return v
}

// address is ADDRESS(row, column, abs, a1, sheet): the text of a reference.
func address(c *Call, args []Value) Value {
	row, code := c.integer(args, 0, 0)
	if code != 0 {
		return ErrorValue(code)
	}
	col, code := c.integer(args, 1, 0)
	if code != 0 {
		return ErrorValue(code)
	}
	abs, code := c.option(args, 2, 1, 1, 4)
	if code != 0 {
		return ErrorValue(code)
	}
	a1 := true
	if len(args) > 3 {
		if a1, code = ToBool(args[3]); code != 0 {
			return ErrorValue(code)
		}
	}
	if row < 1 || row > MaxRows || col < 1 || col > MaxColumns {
		return ErrorValue(ErrorValueError)
	}
	var b strings.Builder
	if len(args) > 4 && !args[4].missing {
		sheet, code := c.Text(args[4])
		if code != 0 {
			return ErrorValue(code)
		}
		if needsQuotes(sheet) {
			sheet = "'" + strings.ReplaceAll(sheet, "'", "''") + "'"
		}
		b.WriteString(sheet)
		b.WriteByte('!')
	}
	absoluteRow, absoluteCol := abs <= 2, abs == 1 || abs == 3
	part := func(absolute bool, letter string, text string, number int) {
		switch {
		case a1:
			if absolute {
				b.WriteByte('$')
			}
			b.WriteString(text)
		case absolute:
			b.WriteString(letter + strconv.Itoa(number))
		default:
			b.WriteString(letter + "[" + strconv.Itoa(number) + "]")
		}
	}
	if a1 {
		part(absoluteCol, "C", ColumnName(int(col)), int(col))
		part(absoluteRow, "R", strconv.Itoa(int(row)), int(row))
	} else {
		part(absoluteRow, "R", "", int(row))
		part(absoluteCol, "C", "", int(col))
	}
	return textResult(b.String())
}

// position is ROW or, for columns, COLUMN. A range of several gives an array
// of their numbers.
func position(columns bool) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		a := Area{Row1: c.at.Row, Column1: c.at.Column, Row2: c.at.Row, Column2: c.at.Column}
		if len(args) > 0 && !args[0].missing {
			v := args[0]
			if v.kind == KindError {
				return v
			}
			areas := v.Areas()
			switch {
			case len(areas) == 0:
				return ErrorValue(ErrorValueError)
			case len(areas) > 1:
				return ErrorValue(ErrorRef)
			}
			a = areas[0]
		}
		first, n := a.Row1, a.Rows()
		if columns {
			first, n = a.Column1, a.Columns()
		}
		if n == 1 {
			return NumberValue(float64(first))
		}
		rows, cols := n, 1
		if columns {
			rows, cols = 1, n
		}
		out := c.NewArray(rows, cols)
		for i := range out.data {
			out.data[i] = NumberValue(float64(first + i))
		}
		return ArrayValue(out)
	}
}

func areasOf(_ *Call, args []Value) Value {
	v := args[0]
	if v.kind == KindError {
		return v
	}
	if v.kind != KindReference {
		return ErrorValue(ErrorValueError)
	}
	return NumberValue(float64(len(v.Areas())))
}

// hyperlink is HYPERLINK(link, friendly_name): the cell shows the name, or
// the link. Following it is up to whoever shows the sheet.
func hyperlink(c *Call, args []Value) Value {
	if len(args) < 2 {
		s, code := c.Text(args[0])
		if code != 0 {
			return ErrorValue(code)
		}
		return textResult(s)
	}
	if args[1].kind == KindBlank {
		return NumberValue(0)
	}
	return args[1]
}

// transpose is TRANSPOSE(array): rows become columns.
func transpose(c *Call, args []Value) Value {
	a := args[0].Array()
	if a == nil {
		return args[0]
	}
	out := c.NewArray(a.cols, a.rows)
	for i, v := range a.data {
		out.data[i%a.cols*a.rows+i/a.cols] = v
	}
	return ArrayValue(out)
}

// getPivotData is GETPIVOTDATA(data_field, pivot_table, field, item, ...).
func getPivotData(c *Call, args []Value) Value {
	field, code := c.Text(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	table := args[1]
	if table.kind == KindError {
		return table
	}
	areas := table.Areas()
	r, ok := c.Resolver().(PivotResolver)
	if !ok || len(areas) != 1 || len(args)%2 != 0 {
		return ErrorValue(ErrorRef)
	}
	var items []PivotItem
	for i := 2; i < len(args); i += 2 {
		name, code := c.Text(args[i])
		if code != 0 {
			return ErrorValue(code)
		}
		items = append(items, PivotItem{Field: name, Item: args[i+1]})
	}
	v, ok := r.PivotData(c.At(), areas[0], field, items)
	if !ok {
		return ErrorValue(ErrorRef)
	}
	return c.supplied(v)
}
