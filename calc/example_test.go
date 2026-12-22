package calc_test

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/calc"
)

// sheet is a resolver over one column of numbers, A1 downwards.
type sheet []float64

func (s sheet) Cell(c calc.Cell) calc.Value {
	if c.Col == 1 && c.Row <= len(s) {
		return calc.NumberValue(s[c.Row-1])
	}
	return calc.Value{}
}

func (s sheet) Cells(a calc.Area, visit func(row, col int, v calc.Value) bool) {
	for row := a.Row1; a.Col1 == 1 && row <= min(a.Row2, len(s)); row++ {
		if !visit(row, 1, calc.NumberValue(s[row-1])) {
			return
		}
	}
}

func Example() {
	f, err := calc.Parse("=SUM(A1:A3)*2")
	if err != nil {
		fmt.Println(err)
		return
	}
	v, err := calc.NewEvaluator(sheet{1, 2, 3}).Eval(context.Background(), f, calc.Cell{Row: 5, Col: 1})
	fmt.Println(v, err)
	// Output: 12 <nil>
}

func ExampleParse() {
	_, err := calc.Parse("SUM(1,")
	fmt.Println(err)
	f, _ := calc.Parse("R[-1]C*2", calc.R1C1(calc.Cell{Row: 2, Col: 2}))
	fmt.Println(f)
	// Output:
	// calc: unexpected end of formula at offset 6
	// B1*2
}

func ExampleTemplates() {
	f, _ := calc.Parse("order.total*1.2", calc.Templates())
	fmt.Println(f.Root.(*calc.BinaryNode).X.(*calc.PathNode).Parts)
	// Output: [order total]
}

func ExampleMaxLength() {
	_, err := calc.Parse("1+2+3", calc.MaxLength(3))
	fmt.Println(err)
	// Output: calc: formula length exceeds the limit of 3
}

func ExampleMaxDepth() {
	_, err := calc.Parse("((1))", calc.MaxDepth(1))
	fmt.Println(err)
	// Output: calc: formula nesting exceeds the limit of 1
}

func ExampleR1C1() {
	f, _ := calc.Parse("A1+$B$2")
	fmt.Println(f.Format(calc.R1C1(calc.Cell{Row: 3, Col: 1})))
	// Output: R[-2]C+R2C2
}

func ExampleStored() {
	f, _ := calc.Parse("LET(x,A1#,CONCAT(x))")
	fmt.Println(f.Format(calc.Stored()))
	// Output: _xlfn.LET(_xlpm.x,_xlfn.ANCHORARRAY(A1),_xlfn.CONCAT(_xlpm.x))
}

func ExampleFormula_Format() {
	f, _ := calc.Parse(" sum( a1 , 2 ) ")
	fmt.Println(f.Format())
	// Output: SUM(A1,2)
}

func ExampleFormula_Shift() {
	f, _ := calc.Parse("A1*$B$1")
	fmt.Println(f.Shift(2, 1))
	// Output: B3*$B$1
}

func ExampleFormula_Adjust() {
	f, _ := calc.Parse("SUM(A1:A5)+Data!B2")
	g, changed := f.Adjust("Sheet1", calc.InsertRows{Sheet: "Sheet1", Row: 2, Count: 3})
	fmt.Println(g, changed)
	g, _ = f.Adjust("Sheet1", calc.RenameSheet{From: "Data", To: "Raw data"})
	fmt.Println(g)
	// Output:
	// SUM(A1:A8)+Data!B2 true
	// SUM(A1:A5)+'Raw data'!B2
}

func ExampleFormula_Precedents() {
	f, _ := calc.Parse("LET(n,COUNT(A:A),n*Rate+Table1[Price])")
	for _, p := range f.Precedents() {
		fmt.Println(&calc.Formula{Root: p})
	}
	// Output:
	// A:A
	// Rate
	// Table1[Price]
}

func ExampleWalk() {
	f, _ := calc.Parse("MAX(B2,C3)+1")
	calc.Walk(f.Root, func(n calc.Node) bool {
		if r, ok := n.(*calc.RefNode); ok {
			fmt.Println(calc.ColumnName(r.From.Col), r.From.Row)
		}
		return true
	})
	// Output:
	// B 2
	// C 3
}

func evaluate(text string, opts ...calc.EvalOption) calc.Value {
	f, err := calc.Parse(text)
	if err != nil {
		return calc.TextValue(err.Error())
	}
	v, err := calc.NewEvaluator(sheet{1, 2, 3}, opts...).Eval(context.Background(), f, calc.Cell{Row: 2, Col: 2})
	if err != nil {
		return calc.TextValue(err.Error())
	}
	return v
}

func ExampleEvaluator_Eval() {
	fmt.Println(evaluate("A1:A3*10"))
	fmt.Println(evaluate("1/0"))
	fmt.Println(evaluate("MAP(SEQUENCE(1,3),LAMBDA(n,n^2))"))
	// Output:
	// {10;20;30}
	// #DIV/0!
	// {1,4,9}
}

func ExampleImplicitIntersection() {
	fmt.Println(evaluate("A1:A3*10", calc.ImplicitIntersection()))
	// Output: 20
}

func ExampleClock() {
	clock := calc.Clock(func() time.Time { return time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC) })
	fmt.Println(evaluate(`"1/15"+0`, clock))
	// Output: 47498
}

func ExampleDate1904() {
	fmt.Println(evaluate("DATE(1904,1,2)", calc.Date1904()))
	// Output: 1
}

func ExampleMaxSteps() {
	fmt.Println(evaluate("SUM(SEQUENCE(100))", calc.MaxSteps(50)))
	// Output: "calc: evaluation steps exceeds the limit of 50"
}

func ExampleMaxArrayCells() {
	fmt.Println(evaluate("SEQUENCE(100)", calc.MaxArrayCells(50)))
	// Output: "calc: cells in an array exceeds the limit of 50"
}

func ExampleMaxRecursion() {
	fmt.Println(evaluate("LET(f,LAMBDA(g,n,IF(n,g(g,n-1),0)),f(f,100))", calc.MaxRecursion(10)))
	// Output: #NUM!
}

func ExampleRegistry_Register() {
	functions := calc.NewRegistry()
	err := functions.Register(calc.Function{
		Name: "SHOUT", MinArgs: 1, MaxArgs: 1,
		Eval: func(_ *calc.Call, args []calc.Value) calc.Value {
			s, code := calc.ToText(args[0])
			if code != 0 {
				return calc.ErrorValue(code)
			}
			return calc.TextValue(strings.ToUpper(s) + "!")
		},
	})
	fmt.Println(err)
	fmt.Println(evaluate(`SHOUT({"a","b"})`, calc.WithFunctions(functions)))
	// Output:
	// <nil>
	// {"A!","B!"}
}

func ExampleStoragePrefix() {
	fmt.Printf("%q %q\n", calc.StoragePrefix("xlookup"), calc.StoragePrefix("SUM"))
	// Output: "_xlfn." ""
}

func ExampleParseNumber() {
	f, ok := calc.ParseNumber("1,234.5%", calc.NumberContext{})
	fmt.Println(f, ok)
	// Output: 12.345 true
}

func ExampleFormatNumber() {
	fmt.Println(calc.FormatNumber(1.0/3), calc.FormatNumber(1.5e20))
	// Output: 0.333333333333333 1.5E+20
}

func ExampleToNumber() {
	f, code := calc.ToNumber(calc.TextValue("abc"), calc.NumberContext{})
	fmt.Println(f, code)
	// Output: 0 #VALUE!
}

func ExampleToText() {
	s, _ := calc.ToText(calc.BoolValue(true))
	fmt.Println(s)
	// Output: TRUE
}

func ExampleToBool() {
	b, code := calc.ToBool(calc.TextValue("false"))
	fmt.Println(b, code == 0)
	// Output: false true
}

func ExampleCompare() {
	fmt.Println(calc.Compare(calc.NumberValue(9), calc.TextValue("1")))
	fmt.Println(calc.Compare(calc.TextValue("abc"), calc.TextValue("ABC")))
	// Output:
	// -1
	// 0
}

func ExamplePower() {
	fmt.Println(calc.Power(-8, 1.0/3), calc.Power(0, 0))
	// Output: -2 #NUM!
}

func ExampleAddSnapped() {
	a, b := 1.1, -1.0
	fmt.Println(calc.AddSnapped(a+b, -0.1))
	// Output: 0
}

func ExampleArrayOf() {
	a := calc.ArrayOf(2, calc.NumberValue(1), calc.NumberValue(2), calc.TextValue("x"), calc.BoolValue(false))
	fmt.Println(calc.ArrayValue(a))
	// Output: {1,2;"x",FALSE}
}

func ExampleNewArray() {
	a := calc.NewArray(1, 2)
	a.Set(0, 1, calc.ErrorValue(calc.ErrorNA))
	fmt.Println(a.Rows(), a.Cols(), a.At(0, 1))
	// Output: 1 2 #N/A
}

func ExampleColumnName() {
	fmt.Println(calc.ColumnName(28))
	// Output: AB
}

// record is a resolver for templates: it has no cells, only fields and names.
type record map[string]calc.Value

func (record) Cell(calc.Cell) calc.Value                        { return calc.Value{} }
func (record) Cells(calc.Area, func(int, int, calc.Value) bool) {}

func (r record) Path(_ calc.Cell, parts []string) (calc.Value, bool) {
	v, ok := r[strings.Join(parts, ".")]
	return v, ok
}

func (record) Name(_ calc.Cell, _, name string) (calc.Definition, bool) {
	if !strings.EqualFold(name, "Gross") {
		return calc.Definition{}, false
	}
	f, err := calc.Parse("LAMBDA(x,x*1.2)")
	return calc.Definition{Formula: f}, err == nil
}

// A resolver offers more than cells by implementing optional interfaces, here
// [calc.PathResolver] and [calc.NameResolver].
func ExampleResolver() {
	items := record{
		"items.price": calc.ArrayValue(calc.ArrayOf(1, calc.NumberValue(10), calc.NumberValue(20))),
		"items.qty":   calc.ArrayValue(calc.ArrayOf(1, calc.NumberValue(1), calc.NumberValue(3))),
	}
	f, _ := calc.Parse("Gross(SUM(items.price*items.qty))", calc.Templates())
	v, _ := calc.NewEvaluator(items).Eval(context.Background(), f, calc.Cell{})
	fmt.Println(v)
	// Output: 84
}

func ExampleCall_Numbers() {
	functions := calc.NewRegistry()
	_ = functions.Register(calc.Function{
		// ArgAny keeps references as they are, so a large range is read cell
		// by cell.
		Name: "SPREAD", MinArgs: 1, MaxArgs: -1, Params: []calc.ArgKind{calc.ArgAny},
		Eval: func(c *calc.Call, args []calc.Value) calc.Value {
			low, high := math.Inf(1), math.Inf(-1)
			if code := c.Numbers(args, func(f float64) { low, high = min(low, f), max(high, f) }); code != 0 {
				return calc.ErrorValue(code)
			}
			return calc.NumberValue(high - low)
		},
	})
	fmt.Println(evaluate("SPREAD(A1:A3,10)", calc.WithFunctions(functions)))
	// Output: 9
}
