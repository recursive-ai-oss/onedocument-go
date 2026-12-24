package calc_test

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

// grid is a small workbook in memory.
type grid struct {
	cells  map[calc.Cell]calc.Value
	sorted []calc.Cell // the keys of cells in row order, rebuilt when stale
}

func (g *grid) set(sheet string, row, col int, v calc.Value) {
	if g.cells == nil {
		g.cells = map[calc.Cell]calc.Value{}
	}
	k := calc.Cell{Sheet: sheet, Row: row, Column: col}
	if _, ok := g.cells[k]; !ok {
		g.sorted = nil
	}
	g.cells[k] = v
}

// put sets cells from "Sheet1!B2" style addresses; the sheet is optional.
func (g *grid) put(address string, v any) {
	at := cellAt(address)
	var x calc.Value
	switch v := v.(type) {
	case int:
		x = calc.NumberValue(float64(v))
	case float64:
		x = calc.NumberValue(v)
	case string:
		x = calc.TextValue(v)
	case bool:
		x = calc.BoolValue(v)
	case calc.ErrorCode:
		x = calc.ErrorValue(v)
	}
	g.set(at.Sheet, at.Row, at.Column, x)
}

func cellAt(address string) calc.Cell {
	f, err := calc.Parse(address)
	if err != nil {
		panic(err)
	}
	r := f.Root.(*calc.RefNode)
	return calc.Cell{Sheet: r.Sheet.First, Row: r.From.Row, Column: r.From.Column}
}

func (g *grid) Cell(c calc.Cell) calc.Value { return g.cells[c] }

func (g *grid) Cells(a calc.Area, visit func(int, int, calc.Value) bool) {
	if g.sorted == nil {
		for k := range g.cells {
			g.sorted = append(g.sorted, k)
		}
		slices.SortFunc(g.sorted, func(x, y calc.Cell) int {
			return cmp.Or(cmp.Compare(x.Sheet, y.Sheet), cmp.Compare(x.Row, y.Row), cmp.Compare(x.Column, y.Column))
		})
	}
	i, _ := slices.BinarySearchFunc(g.sorted, a, func(x calc.Cell, a calc.Area) int {
		return cmp.Or(cmp.Compare(x.Sheet, a.Sheet), cmp.Compare(x.Row, a.Row1))
	})
	for ; i < len(g.sorted); i++ {
		k := g.sorted[i]
		if k.Sheet != a.Sheet || k.Row > a.Row2 {
			return
		}
		if k.Column >= a.Column1 && k.Column <= a.Column2 && !g.cells[k].IsBlank() && !visit(k.Row, k.Column, g.cells[k]) {
			return
		}
	}
}

// book adds the optional interfaces to a grid.
type book struct {
	grid
	sheets   []string
	names    map[string]string
	tables   []calc.Table
	spills   map[calc.Cell]calc.Area
	paths    map[string]calc.Value
	other    map[string]calc.Resolver
	read     []string
	volatile int
}

func (b *book) Sheets() []string { return b.sheets }

func (b *book) Extent(sheet string) (rows, cols int) {
	for k := range b.cells {
		if k.Sheet == sheet {
			rows, cols = max(rows, k.Row), max(cols, k.Column)
		}
	}
	return rows, cols
}

func (b *book) Name(_ calc.Cell, _, name string) (calc.Definition, bool) {
	text, ok := b.names[strings.ToLower(name)]
	if !ok {
		return calc.Definition{}, false
	}
	f, err := calc.Parse(text)
	if err != nil {
		panic(err)
	}
	return calc.Definition{Formula: f}, true
}

func (b *book) Table(at calc.Cell, name string) (calc.Table, bool) {
	for _, t := range b.tables {
		if strings.EqualFold(t.Name, name) || name == "" && t.Range.Contains(at.Row, at.Column) {
			return t, true
		}
	}
	return calc.Table{}, false
}

func (b *book) Spill(c calc.Cell) (calc.Area, bool) {
	a, ok := b.spills[c]
	return a, ok
}

func (b *book) Path(_ calc.Cell, parts []string) (calc.Value, bool) {
	v, ok := b.paths[strings.Join(parts, ".")]
	return v, ok
}

func (b *book) External(name string) (calc.Resolver, bool) {
	r, ok := b.other[name]
	return r, ok
}

func (b *book) Read(_ calc.Cell, a calc.Area) { b.read = append(b.read, a.String()) }
func (b *book) Volatile(calc.Cell)            { b.volatile++ }

func evalText(t *testing.T, r calc.Resolver, at calc.Cell, text string, opts ...calc.EvalOption) string {
	t.Helper()
	var parse []calc.ParseOption
	if strings.HasPrefix(text, "template:") {
		text = strings.TrimPrefix(text, "template:")
		parse = append(parse, calc.WithTemplates())
	}
	f, err := calc.Parse(text, parse...)
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	v, err := calc.NewEvaluator(r, opts...).Eval(context.Background(), f, at)
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return v.String()
}

func testBook() *book {
	b := &book{sheets: []string{"Sheet1", "Sheet2", "Sheet3"}}
	for i := 1; i <= 3; i++ {
		b.set("Sheet1", i, 1, calc.NumberValue(float64(i)))      // A1:A3 = 1,2,3
		b.set("Sheet1", i, 2, calc.NumberValue(float64(10*i)))   // B1:B3 = 10,20,30
		b.set("Sheet2", i, 1, calc.NumberValue(float64(100*i)))  // Sheet2!A1:A3
		b.set("Sheet3", i, 1, calc.NumberValue(float64(1000*i))) // Sheet3!A1:A3
		b.set("Sheet1", i+1, 5, calc.NumberValue(float64(5*i)))  // table data E2:E4
		b.set("Sheet1", i+1, 4, calc.TextValue([]string{"a", "b", "c"}[i-1]))
	}
	b.put("Sheet1!D1", "Item")
	b.put("Sheet1!E1", "Price")
	b.put("Sheet1!C1", "text")
	b.tables = []calc.Table{{Name: "Sales", Range: calc.Area{Sheet: "Sheet1", Row1: 1, Column1: 4, Row2: 4, Column2: 5}, HeaderRows: 1, Columns: []string{"Item", "Price"}}}
	b.names = map[string]string{
		"rate":   "Sheet1!$A$2",
		"data":   "Sheet1!$A$1:$A$3",
		"left":   "Sheet1!XFD1", // the cell to the left of the formula
		"twice":  "LAMBDA(x,x*2)",
		"factr":  "LAMBDA(n,IF(n<2,1,n*factr(n-1)))",
		"loop":   "LAMBDA(n,loop(n+1))",
		"circle": "circle+1",
	}
	b.spills = map[calc.Cell]calc.Area{{Sheet: "Sheet1", Row: 1, Column: 1}: {Sheet: "Sheet1", Row1: 1, Column1: 1, Row2: 3, Column2: 1}}
	items := calc.ArrayValue(calc.ArrayOf(1, calc.NumberValue(2), calc.NumberValue(3)))
	qty := calc.ArrayValue(calc.ArrayOf(1, calc.NumberValue(4), calc.NumberValue(5)))
	b.paths = map[string]calc.Value{"items.price": items, "items.qty": qty, "order.customer.name": calc.TextValue("Ada")}
	other := &grid{}
	other.put("Sheet1!A1", 7)
	b.other = map[string]calc.Resolver{"1": other}
	return b
}

func TestEvaluateOverResolver(t *testing.T) {
	at := calc.Cell{Sheet: "Sheet1", Row: 2, Column: 3}
	for _, tc := range []struct{ formula, want string }{
		{"A1+B1", "11"},
		{"SUM(A1:B3)", "66"},
		{"SUM(A:A)", "6"},
		{"SUM(2:2)", "27"},
		{"SUM(A1:A3*B1:B3)", "140"},
		{"A1:A3*2", "{2;4;6}"},
		{"A:A+0", "{1;2;3;0}"}, // the used extent of the sheet
		{"Z99", "0"},
		{"SUM((A1:A3,B1))", "16"},
		{"SUM(A1:B3 B2:C2)", "20"},
		{"A1:A2 B1:B2", "#NULL!"},
		{"SUM(A1:INDEX(B:B,2))", "33"},
		{"@A1:A3", "2"},
		{"SINGLE(B1:B3)", "20"},
		{"@A1:B1", "#VALUE!"},
		{"SUM(A1#)", "6"},
		{"SUM(B1#)", "#REF!"},
		{"SUM(Sheet1:Sheet3!A1)", "1101"},
		{"SUM(Sheet2!A1:A3)", "600"},
		{"Nope!A1", "#REF!"},
		{"Sheet1!#REF!", "#REF!"},
		{"[1]Sheet1!A1", "7"},
		{"[2]Sheet1!A1", "#REF!"},
		{"SUM(A1.:.A100)", "6"},
		{"ROWS(A1:.A100)", "3"},
		{"rate*10", "20"},
		{"SUM(data)", "6"},
		{"left", "20"}, // B2 is left of C2
		{"twice(4)", "8"},
		{"MAP(data,twice)", "{2;4;6}"},
		{"factr(5)", "120"},
		{"loop(1)", "#NUM!"},
		{"circle", "#NUM!"},
		{"missing_name", "#NAME?"},
		{"NOSUCH(1)", "#NAME?"},
		{"SUM(Sales[Price])", "30"},
		{"SUM(Sales[@Price])", "5"},
		{"ROWS(Sales[#All])", "4"},
		{"COLUMNS(Sales[[#Headers],[Item]:[Price]])", "2"},
		{"Sales[[#Headers],[price]]", `"Price"`},
		{"Sales[#Totals]", "#REF!"},
		{"Sales[Nope]", "#REF!"},
		{"MAP(A1:A3,LAMBDA(x,x*x))", "{1;4;9}"},
		{"REDUCE(0,A1:A3,LAMBDA(a,b,a+b))", "6"},
		{"REDUCE(0,A1:A3,SUM)", "6"},
		{"MAP({1,2},ISERROR)", "{FALSE,FALSE}"},
		{"MAP({1,2},LAMBDA(x,IF(x>1,x,0)))", "{0,2}"},
		{"LET(x,A1:A3,SUM(x))", "6"},
		{"LET(f,LAMBDA(x,[y],IF(ISOMITTED(y),x,x+y)),f(1)+f(1,2))", "4"},
		{"LET(a,2,LAMBDA(b,a*b))(5)", "10"},
		{"IF(TRUE,A1:A3)", "{1;2;3}"},
		{"IF({1,0},\"y\",\"n\")", `{"y","n"}`},
		{"SUM(IF(A1:A3>1,A1:A3,0))", "5"},
		{"IFERROR(1/{1,0},\"e\")", `{1,"e"}`},
		{"INDEX(A1:B3,3,2)", "30"},
		{"MATCH(\"B*\",D2:D4,0)", "2"},
		{"MATCH(2,A1:A3)", "2"},
		{"FILTER(A1:B3,A1:A3>1)", "{2,20;3,30}"},
		{"FILTER(A1:A3,A1:A3>5,\"none\")", `"none"`},
		{"COUNTA(A1:E4)&\"/\"&COUNT(A1:E4)", `"15/9"`},
		{"AVERAGE(A1:A3,C1)", "2"},
		{"MIN(A1:B3)&MAX(A1:B3)", `"130"`},
		{"DATE(2026,12,21)", "46377"},
		{"LEN(\"\U0001F600a\")", "3"},
		{"template:items.price*items.qty", "{8;15}"},
		{"template:SUM(items.price*items.qty)", "23"},
		{"template:\u201cHi \u201d&order.customer.name", `"Hi Ada"`},
		{"template:no.such", "#NAME?"},
		// In a cell formula a dotted name is a defined name, never a path.
		{"items.price", "#NAME?"},
	} {
		b := testBook()
		if got := evalText(t, b, at, tc.formula); got != tc.want {
			t.Errorf("%s = %s, want %s", tc.formula, got, tc.want)
		}
	}
}

func TestImplicitIntersectionMode(t *testing.T) {
	b := testBook()
	at := calc.Cell{Sheet: "Sheet1", Row: 3, Column: 3}
	if got := evalText(t, b, at, "A1:A3*2", calc.WithImplicitIntersection()); got != "6" {
		t.Errorf("legacy formula: %s, want 6", got)
	}
	if got := evalText(t, b, calc.Cell{Sheet: "Sheet1", Row: 2, Column: 4}, "A1:A3", calc.WithImplicitIntersection()); got != "2" {
		t.Errorf("legacy range: %s, want 2", got)
	}
	if got := evalText(t, b, at, "{=A1:A3*2}", calc.WithImplicitIntersection()); got != "{2;4;6}" {
		t.Errorf("legacy array formula: %s", got)
	}
}

func TestObserver(t *testing.T) {
	b := testBook()
	evalText(t, b, calc.Cell{Sheet: "Sheet1", Row: 9, Column: 9}, "SUM(A1:A3)+B1")
	want := []string{"Sheet1!A1:A3", "Sheet1!B1"}
	if !slices.Equal(b.read, want) {
		t.Errorf("read %v, want %v", b.read, want)
	}
	r := calc.NewRegistry()
	if err := r.Register(calc.Function{Name: "tick", Volatile: true, Eval: func(*calc.Call, []calc.Value) calc.Value { return calc.NumberValue(1) }}); err != nil {
		t.Fatal(err)
	}
	evalText(t, b, calc.Cell{}, "TICK()+1", calc.WithFunctions(r))
	f, _ := calc.Parse("1+tick()")
	if b.volatile != 1 || !r.IsVolatile(f) || calc.NewRegistry().IsVolatile(f) {
		t.Errorf("volatile: %d calls", b.volatile)
	}
}

func TestRegistry(t *testing.T) {
	r := calc.NewRegistry()
	double := calc.Function{Name: "Double", MinArgs: 1, MaxArgs: 1, Eval: func(c *calc.Call, args []calc.Value) calc.Value {
		f, code := c.Number(args[0])
		if code != 0 {
			return calc.ErrorValue(code)
		}
		return calc.NumberValue(2 * f)
	}}
	mine := calc.Function{Name: "SUM", MaxArgs: -1, Eval: func(*calc.Call, []calc.Value) calc.Value { return calc.TextValue("mine") }}
	if err := r.Register(double, mine); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(calc.Function{Name: "BAD"}); err == nil {
		t.Error("a function without an implementation was accepted")
	}
	for formula, want := range map[string]string{
		"double(21)":              "42",
		"DOUBLE({1,\"2\",\"x\"})": "{2,4,#VALUE!}",
		"DOUBLE(1/0)":             "#DIV/0!",
		"DOUBLE()":                "#VALUE!",
		"MAP({1,2},Double)":       "{2,4}",
		"SUM(1,2)":                `"mine"`,
	} {
		if got := evalText(t, nil, calc.Cell{}, formula, calc.WithFunctions(r)); got != want {
			t.Errorf("%s = %s, want %s", formula, got, want)
		}
	}
	if got := evalText(t, nil, calc.Cell{}, "SUM(1,2)"); got != "3" {
		t.Errorf("another registry changed the built-in SUM: %s", got)
	}
	if n := r.Names(); !slices.IsSorted(n) || !slices.Contains(n, "DOUBLE") {
		t.Error("Names", n)
	}
}

func TestConversions(t *testing.T) {
	for text, want := range map[string]float64{
		"1": 1, " 2.5 ": 2.5, "-3": -3, "+4": 4, "1,234.5": 1234.5, "1e3": 1000, "5%": 0.05, "$1,000": 1000,
		"-$2": -2, "(3)": -3, "($4.50)": -4.5, "1 1/2": 1.5, "0 1/4": 0.25,
		"1/2/2020": 43832, "2020-01-02": 43832, "2-Jan-2020": 43832, "January 2, 2020": 43832,
		"12:30": 12.5 / 24, "1:30 PM": 13.5 / 24, "24:00": 1, "1/2/2020 12:00": 43832.5, "2/29/1900": 60,
	} {
		got, ok := calc.ParseNumber(text, calc.NumberContext{})
		if !ok || got != want {
			t.Errorf("ParseNumber(%q) = %v, %v; want %v", text, got, ok, want)
		}
	}
	for _, text := range []string{"", "a", "1,00", "1.2.3", "$", "1/2/3/4", "13/13/2020", "2/30/2020", "25:00:99", "--1", "1%%"} {
		if got, ok := calc.ParseNumber(text, calc.NumberContext{}); ok {
			t.Errorf("ParseNumber(%q) = %v, want failure", text, got)
		}
	}
	for f, want := range map[float64]string{
		0: "0", 1.5: "1.5", -0.1: "-0.1", 1e20: "1E+20", 1.5e20: "1.5E+20", 1e19: "10000000000000000000",
		1e-18: "0.000000000000000001", 1e-19: "1E-19", 1.0 / 3: "0.333333333333333", 1.23456789012345e-5: "1.23456789012345E-05",
	} {
		if got := calc.FormatNumber(f); got != want {
			t.Errorf("FormatNumber(%g) = %s, want %s", f, got, want)
		}
	}
}

// What a result too long for a cell (32,767 characters) gives depends on what
// built it: Excel cuts off & and CONCATENATE, CONCAT and TEXTJOIN give #CALC!,
// and REPT, REPLACE and SUBSTITUTE give #VALUE!.
func TestTextLongerThanACell(t *testing.T) {
	for formula, want := range map[string]string{
		`LEN(REPT("a",32767)&"b")`:                         "32767",
		`RIGHT(REPT("a",32766)&"bc")`:                      `"b"`,
		`LEN(REPT("a",32766)&UNICHAR(128512))`:             "32766",
		`LEN(CONCATENATE(REPT("a",32767),"b"))`:            "32767",
		`CONCATENATE(REPT("a",32767),REPT("a",32767),1/0)`: "#DIV/0!",
		`CONCAT(REPT("a",32767),"b")`:                      "#CALC!",
		`TEXTJOIN("",TRUE,REPT("a",32767),"b")`:            "#CALC!",
		`REPT("a",32768)`:                                  "#VALUE!",
		`REPLACE(REPT("a",32767),1,0,"b")`:                 "#VALUE!",
		`SUBSTITUTE(REPT("a",32767),"a","bb",1)`:           "#VALUE!",
	} {
		if got := evalText(t, testBook(), calc.Cell{Row: 9, Column: 9}, formula); got != want {
			t.Errorf("%s = %.20s, want %s", formula, got, want)
		}
	}
}

// The counter adds up the work of evaluations, those that were stopped too.
func TestStepCounter(t *testing.T) {
	f, err := calc.Parse("SUM(SEQUENCE(1000))")
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for range 2 {
		if _, err := calc.NewEvaluator(nil, calc.WithStepCounter(&total)).Eval(context.Background(), f, calc.Cell{}); err != nil {
			t.Fatal(err)
		}
	}
	if total < 4000 {
		t.Error(total)
	}
	before := total
	_, err = calc.NewEvaluator(nil, calc.WithStepCounter(&total), calc.WithMaxSteps(10)).Eval(context.Background(), f, calc.Cell{})
	if err == nil || total <= before {
		t.Error(err, total-before)
	}
}
