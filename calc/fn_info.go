package calc

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/numfmt"
)

// Information functions: the IS tests, conversions that look at a value's
// type, and questions about cells, sheets and the workbook. The facts a value
// does not carry come from optional interfaces of the resolver.

// FormulaResolver tells which cells hold formulas, for ISFORMULA, FORMULATEXT
// and the computed criteria of the database functions. Without it no cell does.
type FormulaResolver interface {
	// Formula returns the formula of the cell as Excel shows it, with its
	// '=' (and braces for a legacy array formula), and false when the cell
	// holds no formula.
	Formula(c Cell) (string, bool)
}

// CellStyle is what CELL reports about the look of a cell.
type CellStyle struct {
	// NumberFormat is the format code; "" is General.
	NumberFormat string
	// Width is the column width in characters of the standard font; 0 stands
	// for the standard width, 8.43.
	Width float64
	// CustomWidth says that the column's width was set by hand.
	CustomWidth bool
	// Prefix is the alignment mark of a text constant: "'" for left, `"` for
	// right, "^" for centred, `\` for fill and "" for none.
	Prefix string
	// Unlocked is set when the cell can be changed on a protected sheet.
	Unlocked bool
}

// CellStyleResolver describes cells, for CELL. Without it every cell has the
// General format, the standard width and is locked.
type CellStyleResolver interface {
	// CellStyle returns the style in effect for the cell.
	CellStyle(c Cell) CellStyle
}

// FileResolver names the workbook's file, for CELL("filename") and the
// addresses of cells on other sheets. Without it the workbook counts as never
// saved.
type FileResolver interface {
	// FileName returns the directory, ending in a separator, and the name of
	// the file, for example `C:\Books\` and "Sales.xlsx".
	FileName() (dir, name string)
}

// InfoResolver answers INFO about the environment.
type InfoResolver interface {
	// Info returns the value for the kind, in lower case: "directory",
	// "numfile", "origin", "osversion", "recalc", "release" or "system". It
	// returns false to leave the default.
	Info(kind string) (Value, bool)
}

func init() {
	is := func(name string, test func(Value) bool) Function {
		return Function{Name: name, MinArgs: 1, MaxArgs: 1, HandlesErrors: true,
			Eval: func(_ *Call, args []Value) Value { return BoolValue(test(args[0])) }}
	}
	ref := []ArgKind{ArgAny}
	register(
		is("ISBLANK", func(v Value) bool { return v.kind == KindBlank }),
		is("ISNUMBER", func(v Value) bool { return v.kind == KindNumber }),
		is("ISTEXT", func(v Value) bool { return v.kind == KindText }),
		is("ISNONTEXT", func(v Value) bool { return v.kind != KindText }),
		is("ISLOGICAL", func(v Value) bool { return v.kind == KindBool }),
		is("ISERR", func(v Value) bool { return v.kind == KindError && v.code != ErrorNA }),
		is("ISNA", func(v Value) bool { return v.kind == KindError && v.code == ErrorNA }),
		Function{Name: "ISEVEN", MinArgs: 1, MaxArgs: 1, Eval: evenOrOdd(false)},
		Function{Name: "ISODD", MinArgs: 1, MaxArgs: 1, Eval: evenOrOdd(true)},
		Function{Name: "ISREF", MinArgs: 1, MaxArgs: 1, Params: ref, Eval: func(_ *Call, args []Value) Value {
			return BoolValue(args[0].kind == KindReference)
		}},
		Function{Name: "ISFORMULA", MinArgs: 1, MaxArgs: 1, Params: ref, Eval: isFormula},
		Function{Name: "FORMULATEXT", MinArgs: 1, MaxArgs: 1, Params: ref, Eval: formulaText},
		Function{Name: "N", MinArgs: 1, MaxArgs: 1, Params: ref, Eval: valueOf(func(v Value) Value {
			switch v.kind {
			case KindNumber, KindBool:
				return NumberValue(v.num)
			case KindError:
				return v
			}
			return NumberValue(0)
		})},
		Function{Name: "T", MinArgs: 1, MaxArgs: 1, Params: ref, Eval: valueOf(func(v Value) Value {
			switch v.kind {
			case KindText, KindError:
				return v
			}
			return TextValue("")
		})},
		Function{Name: "NA", MinArgs: 0, MaxArgs: 0, Eval: func(*Call, []Value) Value { return ErrorValue(ErrorNA) }},
		Function{Name: "TYPE", MinArgs: 1, MaxArgs: 1, Params: ref, Eval: typeOf},
		Function{Name: "ERROR.TYPE", MinArgs: 1, MaxArgs: 1, HandlesErrors: true, Eval: errorType},
		Function{Name: "SHEET", MinArgs: 0, MaxArgs: 1, Params: ref, Eval: sheetNumber},
		Function{Name: "SHEETS", MinArgs: 0, MaxArgs: 1, Params: ref, Eval: sheetCount},
		Function{Name: "CELL", MinArgs: 1, MaxArgs: 2, Params: []ArgKind{ArgScalar, ArgAny}, Volatile: true, Eval: cellInfo},
		Function{Name: "INFO", MinArgs: 1, MaxArgs: 1, Volatile: true, Eval: infoFunc},
	)
}

func evenOrOdd(odd bool) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		if args[0].kind == KindBool {
			return ErrorValue(ErrorValueError)
		}
		f, code := c.Number(args[0])
		if code != 0 {
			return ErrorValue(code)
		}
		return BoolValue((math.Mod(math.Trunc(f), 2) != 0) == odd)
	}
}

// valueOf builds N and T: an array converts element by element, a range by its
// first cell.
func valueOf(convert func(Value) Value) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		v := args[0]
		if areas := v.Areas(); len(areas) > 0 {
			a := areas[0]
			a.Row2, a.Column2 = a.Row1, a.Column1
			return convert(c.cell(a))
		}
		return c.Lift(func(v []Value) Value { return convert(v[0]) }, v)
	}
}

func typeOf(c *Call, args []Value) Value {
	v := args[0]
	if len(v.Areas()) > 1 {
		return NumberValue(16)
	}
	switch v = c.Value(v); v.kind {
	case KindText:
		return NumberValue(2)
	case KindBool:
		return NumberValue(4)
	case KindError:
		return NumberValue(16)
	case KindArray:
		return NumberValue(64)
	case KindLambda:
		return NumberValue(128)
	}
	return NumberValue(1)
}

// errorNumbers are the numbers ERROR.TYPE gives.
var errorNumbers = map[ErrorCode]int{
	ErrorNull: 1, ErrorDiv0: 2, ErrorValueError: 3, ErrorRef: 4, ErrorName: 5, ErrorNum: 6, ErrorNA: 7,
	ErrorGettingData: 8, ErrorSpill: 9, ErrorConnect: 10, ErrorBlocked: 11, ErrorUnknown: 12,
	ErrorField: 13, ErrorCalc: 14,
}

func errorType(_ *Call, args []Value) Value {
	if n, ok := errorNumbers[args[0].code]; ok && args[0].kind == KindError {
		return NumberValue(float64(n))
	}
	return ErrorValue(ErrorNA)
}

// eachCell answers a question about every cell of a range, as one value or an
// array of the range's shape.
func (c *Call) eachCell(v Value, f func(Cell) Value) Value {
	if v.kind == KindError {
		return v
	}
	areas := v.Areas()
	if len(areas) != 1 {
		return ErrorValue(ErrorValueError)
	}
	a := areas[0]
	at := func(r, k int) Value {
		if a.Book != "" {
			return ErrorValue(ErrorNA)
		}
		return f(Cell{Sheet: a.Sheet, Row: a.Row1 + r, Column: a.Column1 + k})
	}
	rows, cols := a.Rows(), a.Columns()
	if rows == 1 && cols == 1 {
		return at(0, 0)
	}
	if e := c.e.extent; e != nil && (rows == MaxRows || cols == MaxColumns) {
		lastRow, lastCol := e.Extent(a.Sheet)
		if rows == MaxRows {
			rows = max(min(lastRow, MaxRows), 1)
		}
		if cols == MaxColumns {
			cols = max(min(lastCol, MaxColumns), 1)
		}
	}
	out := c.NewArray(rows, cols)
	for i := range out.data {
		out.data[i] = at(i/cols, i%cols)
	}
	return ArrayValue(out)
}

func (c *Call) formulaOf(cell Cell) (string, bool) {
	if r, ok := c.Resolver().(FormulaResolver); ok {
		return r.Formula(cell)
	}
	return "", false
}

func isFormula(c *Call, args []Value) Value {
	return c.eachCell(args[0], func(cell Cell) Value {
		_, ok := c.formulaOf(cell)
		return BoolValue(ok)
	})
}

func formulaText(c *Call, args []Value) Value {
	return c.eachCell(args[0], func(cell Cell) Value {
		s, ok := c.formulaOf(cell)
		if !ok {
			return ErrorValue(ErrorNA)
		}
		return textResult(s)
	})
}

// sheetNames returns the sheets of the workbook, or nil when the resolver does
// not know them.
func (c *Call) sheetNames() []string {
	if c.e.sheets == nil {
		return nil
	}
	return c.e.sheets.Sheets()
}

func sheetIndex(sheets []string, name string) int {
	for i, s := range sheets {
		if strings.EqualFold(s, name) {
			return i
		}
	}
	return -1
}

// sheetNumber is SHEET(value): the position of the sheet of a reference, of
// the sheet or table named, or of the formula's own sheet.
func sheetNumber(c *Call, args []Value) Value {
	sheets := c.sheetNames()
	name := c.at.Sheet
	if len(args) > 0 && !args[0].missing {
		v := args[0]
		switch v.kind {
		case KindError:
			return v
		case KindReference:
			name = v.Areas()[0].Sheet
		case KindText:
			name = v.str
			if sheetIndex(sheets, name) < 0 {
				if c.e.tables == nil {
					return ErrorValue(ErrorNA)
				}
				t, ok := c.e.tables.Table(c.at, name)
				if !ok {
					return ErrorValue(ErrorNA)
				}
				name = t.Range.Sheet
			}
		default:
			return ErrorValue(ErrorNA)
		}
	}
	if i := sheetIndex(sheets, name); i >= 0 {
		return NumberValue(float64(i + 1))
	}
	// A formula that names no sheet is on the first.
	if name == "" || sheets == nil && name == c.at.Sheet {
		return NumberValue(1)
	}
	return ErrorValue(ErrorNA)
}

// sheetCount is SHEETS(reference): the sheets a reference spans, or all of
// them.
func sheetCount(c *Call, args []Value) Value {
	if len(args) == 0 || args[0].missing {
		return NumberValue(float64(max(len(c.sheetNames()), 1)))
	}
	v := args[0]
	if v.kind == KindError {
		return v
	}
	areas := v.Areas()
	if len(areas) == 0 {
		return ErrorValue(ErrorValueError)
	}
	seen := map[string]bool{}
	for _, a := range areas {
		c.Step(1)
		seen[strings.ToLower(a.Sheet)] = true
	}
	return NumberValue(float64(len(seen)))
}

func (c *Call) styleOf(cell Cell) CellStyle {
	if r, ok := c.Resolver().(CellStyleResolver); ok {
		return r.CellStyle(cell)
	}
	return CellStyle{}
}

func (c *Call) fileName() (dir, name string) {
	if r, ok := c.Resolver().(FileResolver); ok {
		return r.FileName()
	}
	return "", ""
}

// standardWidth is the column width of a new sheet, in characters.
const standardWidth = 8.43

// cellInfo is CELL(info_type, reference). Without a reference it describes the
// formula's own cell; Excel describes the cell changed last, which a file does
// not record.
func cellInfo(c *Call, args []Value) Value {
	kind, code := c.Text(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	a := Area{Sheet: c.at.Sheet, Row1: c.at.Row, Column1: c.at.Column}
	given := len(args) > 1 && !args[1].missing
	if given {
		if args[1].kind == KindError {
			return args[1]
		}
		areas := args[1].Areas()
		if len(areas) == 0 {
			return ErrorValue(ErrorValueError)
		}
		a = areas[0]
	}
	a.Row2, a.Column2 = a.Row1, a.Column1
	cell := Cell{Sheet: a.Sheet, Row: a.Row1, Column: a.Column1}
	// A formula does not read itself.
	content := func() Value {
		if !given {
			return Value{}
		}
		return c.cell(a)
	}
	// format is what CELL("format") reports; a code Excel would refuse
	// counts as General.
	format := func() string {
		f, err := numfmt.Parse(c.styleOf(cell).NumberFormat)
		if err != nil {
			return "G"
		}
		return f.CellCode()
	}
	switch strings.ToLower(kind) {
	case "address":
		s := "$" + ColumnName(a.Column1) + "$" + strconv.Itoa(a.Row1)
		if a.Book != "" || !strings.EqualFold(a.Sheet, c.at.Sheet) {
			_, name := c.fileName()
			if a.Book != "" {
				name = a.Book
			}
			sheet := a.Sheet
			if name != "" {
				sheet = "[" + name + "]" + sheet
			}
			if needsQuotes(a.Sheet) || strings.ContainsAny(name, " '()") {
				sheet = "'" + strings.ReplaceAll(sheet, "'", "''") + "'"
			}
			s = sheet + "!" + s
		}
		return textResult(s)
	case "row":
		return NumberValue(float64(a.Row1))
	case "col":
		return NumberValue(float64(a.Column1))
	case "contents":
		v := content()
		if v.kind == KindBlank {
			return NumberValue(0)
		}
		return v
	case "type":
		switch content().kind {
		case KindBlank:
			return TextValue("b")
		case KindText:
			if _, ok := c.formulaOf(cell); !ok {
				return TextValue("l")
			}
		}
		return TextValue("v")
	case "format":
		return TextValue(format())
	case "color":
		return boolNumber(strings.Contains(format(), "-"))
	case "parentheses":
		return boolNumber(strings.HasSuffix(format(), "()"))
	case "prefix":
		return TextValue(c.styleOf(cell).Prefix)
	case "protect":
		return boolNumber(!c.styleOf(cell).Unlocked)
	case "width":
		style := c.styleOf(cell)
		width := style.Width
		if width <= 0 {
			width = standardWidth
		}
		out := c.NewArray(1, 2)
		out.data[0] = NumberValue(math.Floor(width))
		out.data[1] = BoolValue(!style.CustomWidth)
		return ArrayValue(out)
	case "filename":
		dir, name := c.fileName()
		if name == "" {
			return TextValue("")
		}
		return textResult(dir + "[" + name + "]" + a.Sheet)
	}
	return ErrorValue(ErrorValueError)
}

func infoFunc(c *Call, args []Value) Value {
	s, code := c.Text(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	kind := strings.ToLower(s)
	var fallback Value
	switch kind {
	case "directory":
		fallback = ErrorValue(ErrorNA)
		if dir, _ := c.fileName(); dir != "" {
			fallback = TextValue(dir)
		}
	case "numfile":
		fallback = NumberValue(float64(max(len(c.sheetNames()), 1)))
	case "origin":
		fallback = TextValue("$A:$A$1")
	case "osversion":
		fallback = TextValue("Windows (64-bit) NT 10.00")
	case "recalc":
		fallback = TextValue("Automatic")
	case "release":
		fallback = TextValue("16.0")
	case "system":
		fallback = TextValue("pcdos")
	case "memavail", "memused", "totmem":
		// Excel no longer reports these.
		return ErrorValue(ErrorNA)
	default:
		return ErrorValue(ErrorValueError)
	}
	if r, ok := c.Resolver().(InfoResolver); ok {
		if v, ok := r.Info(kind); ok {
			return c.supplied(v)
		}
	}
	return fallback
}

// boolNumber is 1 for true and 0 for false.
func boolNumber(b bool) Value {
	if b {
		return NumberValue(1)
	}
	return NumberValue(0)
}
