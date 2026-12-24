package calc_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
)

// dump writes the structure of a tree without source positions.
func dump(n calc.Node) string {
	var b strings.Builder
	calc.Walk(n, func(n calc.Node) bool {
		switch x := n.(type) {
		case *calc.NumberLit:
			b.WriteString("num " + strconv.FormatFloat(x.Value, 'g', -1, 64))
		case *calc.TextLit:
			b.WriteString("text " + strconv.Quote(x.Value))
		case *calc.BoolLit:
			b.WriteString("bool " + strconv.FormatBool(x.Value))
		case *calc.ErrorLit:
			b.WriteString("error " + x.Code.String() + " " + x.Sheet.Path + x.Sheet.Book + x.Sheet.First)
		case *calc.ArrayLit:
			b.WriteString("array " + strconv.Itoa(x.Rows) + "x" + strconv.Itoa(x.Columns))
		case *calc.MissingNode:
			b.WriteString("missing")
		case *calc.RefNode:
			y := *x
			y.Pos = calc.Pos{}
			if y.Shape == calc.RefCell {
				y.To = y.From
			}
			b.WriteString("ref ")
			b.WriteString(describe(y.Sheet, y.Shape, y.Trim, y.From, y.To))
		case *calc.NameNode:
			b.WriteString("name " + describe(x.Sheet) + x.Name + strconv.FormatBool(x.Optional))
		case *calc.TableNode:
			b.WriteString("table " + describe(x.Sheet, x.Table, x.Items, x.First, x.Last))
		case *calc.PathNode:
			b.WriteString("path " + strings.Join(x.Parts, "/"))
		case *calc.UnaryNode:
			b.WriteString("unary " + x.Op.String())
		case *calc.BinaryNode:
			b.WriteString("binary " + x.Op.String())
		case *calc.ParenNode:
			b.WriteString("paren")
		case *calc.CallNode:
			b.WriteString("call " + strings.ToUpper(x.Name) + " " + strconv.Itoa(len(x.Args)))
		case *calc.InvokeNode:
			b.WriteString("invoke " + strconv.Itoa(len(x.Args)))
		}
		b.WriteByte(';')
		return true
	})
	return b.String()
}

// roundTrip checks that every way of writing f parses back to the same tree.
func roundTrip(t *testing.T, f *calc.Formula, parse ...calc.ParseOption) {
	t.Helper()
	origin := calc.Cell{Row: 70, Column: 9}
	for name, form := range map[string]struct {
		format []calc.FormatOption
		parse  []calc.ParseOption
	}{
		"display": {nil, parse},
		"stored":  {[]calc.FormatOption{calc.Stored()}, parse},
		"r1c1":    {[]calc.FormatOption{calc.R1C1(origin)}, append(slices.Clone(parse), calc.R1C1(origin))},
	} {
		// R1C1 parsing replaces any notation of the input.
		text := f.Format(form.format...)
		g, err := calc.Parse(text, form.parse...)
		if errors.Is(err, calc.ErrLimit) {
			continue // the stored form of a formula at a limit may pass it
		}
		if err != nil {
			t.Errorf("%s form %q: %v", name, text, err)
			continue
		}
		if dump(g.Root) != dump(f.Root) || g.Array != f.Array {
			t.Errorf("%s form %q parses differently:\n%s\n%s", name, text, dump(f.Root), dump(g.Root))
		}
		if again := g.Format(form.format...); again != text {
			t.Errorf("%s form is not stable: %q then %q", name, text, again)
		}
	}
}

func TestPrint(t *testing.T) {
	for _, tc := range []struct{ in, display, stored string }{
		{"=1+2*3", "1+2*3", ""},
		{" ( 1 + 2 ) * 3 ", "(1+2)*3", ""},
		{"-2^2%", "-2^2%", ""},
		{"2^-1", "2^-1", ""},
		{"a1:b2 b1:c3", "A1:B2 B1:C3", ""},
		{"SUM((A1:A3,C1))", "SUM((A1:A3,C1))", ""},
		{"$A$1:B$2", "$A$1:B$2", ""},
		{"A:A+$1:$3", "A:A+$1:$3", ""},
		{"A1 : B2", "A1:B2", ""},
		{"A1:B2:C3", "A1:B2:C3", ""},
		{"A1:INDEX(B:B,2)", "A1:INDEX(B:B,2)", ""},
		{"A1.:B2+A1:.B2+A:.A+1.:.3", "A1.:B2+A1:.B2+A:.A+1.:.3", ""},
		{"Sheet1!A1+'My Sheet'!B2:C3", "Sheet1!A1+'My Sheet'!B2:C3", ""},
		{"'It''s'!A1", "'It''s'!A1", ""},
		{"SUM(Jan:Mar!A1)", "SUM(Jan:Mar!A1)", ""},
		{"'Q1 data:Q2 data'!A1", "'Q1 data:Q2 data'!A1", ""},
		{"[1]Sheet1!A1+[1]!Total", "[1]Sheet1!A1+[1]!Total", ""},
		{`'C:\dir\[Book.xlsx]Sheet 1'!$A$1`, `'C:\dir\[Book.xlsx]Sheet 1'!$A$1`, ""},
		{"'A1'!B2+'TRUE'!B2+'2020'!B2", "'A1'!B2+'TRUE'!B2+'2020'!B2", ""},
		{"Sheet1!#REF!+#ref!+#N/A", "Sheet1!#REF!+#REF!+#N/A", ""},
		{"Sheet1!Rate*tax.rate", "Sheet1!Rate*tax.rate", ""},
		{"Table1[Price]", "Table1[Price]", ""},
		{"Table1[[#Headers],[#Data],[Unit price]]", "Table1[[#Headers],[#Data],[Unit price]]", ""},
		{"Table1[[A]:[B]]+Table1[#All]+Table1[]", "Table1[[A]:[B]]+Table1[#All]+Table1[]", ""},
		{"[@Price]*[@[Unit price]]+Table1[@]", "[@Price]*[@[Unit price]]+Table1[@]", "[[#This Row],[Price]]*[[#This Row],[Unit price]]+Table1[#This Row]"},
		{"Table1[[#This Row],[Qty]]", "Table1[@Qty]", "Table1[[#This Row],[Qty]]"},
		{"Table1[a'[1']'#]", "Table1[a'[1']'#]", ""},
		{"[Price]", "[Price]", ""},
		{`{1,-2.5;"a",TRUE}+{#N/A}`, `{1,-2.5;"a",TRUE}+{#N/A}`, ""},
		{`"say ""hi"""&""`, `"say ""hi"""&""`, ""},
		{"1.50e3+.5+1E+300+1e-5", "1500+0.5+1E+300+0.00001", ""},
		{"0.1234567890123456789", "0.12345678901234568", ""},
		{"sum( 1 , , 2 )+F()", "SUM(1,,2)+F()", ""},
		{"_xlfn.CONCAT(A1)&concat(A1)", "CONCAT(A1)&CONCAT(A1)", "_xlfn.CONCAT(A1)&_xlfn.CONCAT(A1)"},
		{"_xlfn._xlws.FILTER(A1:A2,B1:B2)", "FILTER(A1:A2,B1:B2)", "_xlfn._xlws.FILTER(A1:A2,B1:B2)"},
		{"_xlfn.NEWTHING(1)+MyFunc(2)", "_xlfn.NEWTHING(1)+MyFunc(2)", ""},
		{"_xlfn.SINGLE(A1:A3)+@B1", "@A1:A3+@B1", "_xlfn.SINGLE(A1:A3)+_xlfn.SINGLE(B1)"},
		{"_xlfn.ANCHORARRAY(A1)+B1#", "A1#+B1#", "_xlfn.ANCHORARRAY(A1)+_xlfn.ANCHORARRAY(B1)"},
		{"LET(x,1,y,x+1,x*y)", "LET(x,1,y,x+1,x*y)", "_xlfn.LET(_xlpm.x,1,_xlpm.y,_xlpm.x+1,_xlpm.x*_xlpm.y)"},
		{"_xlfn.LAMBDA(_xlpm.x,_xlop.y,_xlpm.x)(1)", "LAMBDA(x,[y],x)(1)", "_xlfn.LAMBDA(_xlpm.x,_xlop.y,_xlpm.x)(1)"},
		{"LET(f,LAMBDA(n,n),f(2))", "LET(f,LAMBDA(n,n),f(2))", "_xlfn.LET(_xlpm.f,_xlfn.LAMBDA(_xlpm.n,_xlpm.n),_xlpm.f(2))"},
		{"{=A1:A3*2}", "{=A1:A3*2}", ""},
		{"-(A1) %", "-(A1)%", ""},
	} {
		f, err := calc.Parse(tc.in)
		if err != nil {
			t.Errorf("%q: %v", tc.in, err)
			continue
		}
		if got := f.String(); got != tc.display {
			t.Errorf("%q prints %q, want %q", tc.in, got, tc.display)
		}
		stored := tc.stored
		if stored == "" {
			stored = tc.display
		}
		if got := f.Format(calc.Stored()); got != stored {
			t.Errorf("%q is stored %q, want %q", tc.in, got, stored)
		}
		roundTrip(t, f)
	}
}

func TestR1C1(t *testing.T) {
	origin := calc.R1C1(calc.Cell{Row: 5, Column: 3})
	for in, a1 := range map[string]string{
		"R1C1":             "$A$1",
		"R[1]C[1]+RC":      "D6+C5",
		"R[-1]C:R[-1]C[2]": "C4:E4",
		"R5C+RC7":          "C$5+$G5",
		"R1:R3":            "$1:$3",
		"R[1]:R[2]":        "6:7",
		"C[-1]:C[1]":       "B:D",
		"R+C2":             "5:5+$B:$B",
		"R[-5]C":           "C1048576", // wraps around the sheet
		"Sheet2!R1C1:R2C2": "Sheet2!$A$1:$B$2",
		"R1C1#":            "$A$1#",
	} {
		f, err := calc.Parse(in, origin)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if got := f.String(); got != a1 {
			t.Errorf("%q = %q in A1, want %q", in, got, a1)
		}
	}
	f, _ := calc.Parse("A1+$B$2+C:C+5:5")
	if got, want := f.Format(origin), "R[-4]C[-2]+R2C2+C+R"; got != want {
		t.Errorf("R1C1 form %q, want %q", got, want)
	}
}

func TestSyntaxErrors(t *testing.T) {
	for in, offset := range map[string]int{
		"": 0, "1+": 2, "SUM(1": 5, "(1,)": 3, "1 2": 2, "A1!!": 3, `"abc`: 0, "'abc'": 5, "#WRONG": 0,
		"{1;2,3}": 6, "{A1}": 1, "Table1[": 7, "1)": 1, "=1=": 3, "1e400": 0, "{=1": 0, "A1 & & 2": 5,
	} {
		_, err := calc.Parse(in)
		var e *calc.SyntaxError
		if !errors.As(err, &e) || !errors.Is(err, calc.ErrSyntax) || !errors.Is(err, diag.ErrInvalid) || errors.Is(err, diag.ErrLimit) {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if e.Offset != offset {
			t.Errorf("%q: error at %d (%s), want %d", in, e.Offset, e.Msg, offset)
		}
	}
	if _, err := calc.Parse("a..b", calc.WithTemplates()); !errors.Is(err, calc.ErrSyntax) {
		t.Errorf("empty path step: %v", err)
	}
}

func TestPositions(t *testing.T) {
	text := "= SUM(A1, 2) + 3 "
	f, err := calc.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	calc.Walk(f.Root, func(n calc.Node) bool {
		got = append(got, text[n.Position().Start:n.Position().End])
		return true
	})
	want := []string{"SUM(A1, 2) + 3", "SUM(A1, 2)", "A1", "2", "3"}
	if !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestShift(t *testing.T) {
	for _, tc := range []struct {
		in         string
		rows, cols int
		want       string
	}{
		{"A1+$A1+A$1+$A$1", 2, 1, "B3+$A3+B$1+$A$1"},
		{"SUM(A2:B3)+A:A+2:2", -1, 1, "SUM(B1:C2)+B:B+1:1"},
		{"A1+B2", -1, 0, "#REF!+B1"},
		{"XFD1", 0, 1, "#REF!"},
		{"Sheet2!A1*Total", 1, 1, "Sheet2!B2*Total"},
	} {
		f, _ := calc.Parse(tc.in)
		if got := f.Shift(tc.rows, tc.cols).String(); got != tc.want {
			t.Errorf("Shift(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if f.String() != tc.in {
			t.Errorf("Shift changed its receiver %q", tc.in)
		}
	}
}

func TestAdjust(t *testing.T) {
	order := []string{"Jan", "Feb", "Mar"}
	for _, tc := range []struct {
		in   string
		edit calc.Edit
		want string
	}{
		{"A1+A5+$A$5", calc.InsertRows{Sheet: "s", Row: 3, Count: 2}, "A1+A7+$A$7"},
		{"SUM(A1:A5)+Other!A5", calc.InsertRows{Sheet: "s", Row: 3, Count: 1}, "SUM(A1:A6)+Other!A5"},
		{"s!A5+A:A", calc.InsertRows{Sheet: "S", Row: 1, Count: 1}, "s!A6+A:A"},
		{"A1048576+SUM(A2:A1048576)", calc.InsertRows{Sheet: "s", Row: 1, Count: 1}, "#REF!+SUM(A3:A1048576)"},
		{"SUM(A1:A9)", calc.DeleteRows{Sheet: "s", Row: 2, Count: 3}, "SUM(A1:A6)"},
		{"SUM(A3:A9)+SUM(A1:A3)", calc.DeleteRows{Sheet: "s", Row: 2, Count: 3}, "SUM(A2:A6)+SUM(A1:A1)"},
		{"A3+A8+SUM(2:4)", calc.DeleteRows{Sheet: "s", Row: 2, Count: 3}, "#REF!+A5+SUM(#REF!)"},
		{"B1+SUM(A:D)+3:3", calc.InsertColumns{Sheet: "s", Column: 2, Count: 1}, "C1+SUM(A:E)+3:3"},
		{"SUM(A1:D1)+B1+D1", calc.DeleteColumns{Sheet: "s", Column: 2, Count: 2}, "SUM(A1:B1)+#REF!+B1"},
		{"SUM(B9:B1)", calc.DeleteRows{Sheet: "s", Row: 1, Count: 1}, "SUM(B8:B1)"},
		{"A1+B2+SUM(A1:B2)+A3+D4", calc.MoveCells{From: calc.Area{Sheet: "s", Row1: 1, Column1: 1, Row2: 2, Column2: 2}, ToRow: 4, ToColumn: 4}, "D4+E5+SUM(D4:E5)+A3+#REF!"},
		{"A1+s!A1+C1", calc.MoveCells{From: calc.Area{Sheet: "s", Row1: 1, Column1: 1, Row2: 1, Column2: 1}, ToSheet: "t", ToRow: 2, ToColumn: 2}, "t!B2+t!B2+C1"},
		{"Old!A1+SUM(Old:Mar!B2)+Old!Name", calc.RenameSheet{From: "old", To: "New name"}, "'New name'!A1+SUM('New name:Mar'!B2)+'New name'!Name"},
		{"Jan!A1+SUM(Jan:Mar!A1)+Feb!A1", calc.DeleteSheet{Sheet: "Jan", Order: order}, "#REF!A1+SUM(Feb:Mar!A1)+Feb!A1"},
		{"SUM(Feb:Mar!A1)+SUM(Jan:Mar!A1)", calc.DeleteSheet{Sheet: "Mar", Order: order}, "SUM(Feb!A1)+SUM(Jan:Feb!A1)"},
		{"[1]s!A5+SUM(s:t!A5)+T[col]+Name", calc.InsertRows{Sheet: "s", Row: 1, Count: 1}, "[1]s!A5+SUM(s:t!A5)+T[col]+Name"},
	} {
		f, err := calc.Parse(tc.in)
		if err != nil {
			t.Fatal(err)
		}
		g, changed := f.Adjust("s", tc.edit)
		if g.String() != tc.want || changed != (tc.want != tc.in) {
			t.Errorf("Adjust(%q, %T) = %q (changed %v), want %q", tc.in, tc.edit, g, changed, tc.want)
		}
	}
}

func TestPrecedents(t *testing.T) {
	f, err := calc.Parse("LET(x,rate*A1,f,LAMBDA(y,y+x+data),f(B2)+other(T[c])+SUM(C:C))")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range f.Precedents() {
		got = append(got, (&calc.Formula{Root: n}).String())
	}
	slices.Sort(got)
	want := []string{"A1", "B2", "C:C", "T[c]", "data", "other", "rate"}
	if !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

// One test per limit.

func TestParseLimits(t *testing.T) {
	long := "1" + strings.Repeat("+1", calc.DefaultMaxLength/2)
	for name, text := range map[string]string{
		"length":      long,
		"parentheses": strings.Repeat("(", 600) + "1" + strings.Repeat(")", 600),
		"prefixes":    strings.Repeat("-", 600) + "1",
		"calls":       strings.Repeat("N(", 600) + "1" + strings.Repeat(")", 600),
		"invokes":     "f()" + strings.Repeat("(g()", 600) + strings.Repeat(")", 600),
	} {
		_, err := calc.Parse(text)
		var limit *calc.LimitError
		if !errors.As(err, &limit) || !errors.Is(err, calc.ErrLimit) || !errors.Is(err, diag.ErrLimit) || errors.Is(err, diag.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := calc.Parse("((1))", calc.WithMaxDepth(1)); !errors.Is(err, calc.ErrLimit) {
		t.Error("MaxDepth:", err)
	}
	if _, err := calc.Parse("1+1", calc.WithMaxLength(2)); !errors.Is(err, calc.ErrLimit) {
		t.Error("MaxLength:", err)
	}
	// The longest chain the length allows nests deeply but parses, prints
	// and evaluates.
	chain := long[:calc.DefaultMaxLength-1]
	if got := evalText(t, nil, calc.Cell{}, chain); got != "32768" {
		t.Error("chain:", got)
	}
	f, _ := calc.Parse(chain)
	if f.String() != chain {
		t.Error("chain does not print back")
	}
}

func evalErr(t *testing.T, r calc.Resolver, text string, opts ...calc.EvalOption) error {
	t.Helper()
	f, err := calc.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	_, err = calc.NewEvaluator(r, opts...).Eval(context.Background(), f, calc.Cell{Sheet: "Sheet1", Row: 1, Column: 30})
	return err
}

func TestEvalLimits(t *testing.T) {
	b := testBook()
	for _, tc := range []struct {
		formula string
		opt     calc.EvalOption
	}{
		{"SEQUENCE(1000000,1000)", nil},
		{"MAKEARRAY(1000000,100,LAMBDA(r,c,1))", nil},
		{"SEQUENCE(1,100)*SEQUENCE(100)", calc.WithMaxArrayCells(1000)},
		{"REDUCE(0,SEQUENCE(1000),LAMBDA(a,b,a+b))", calc.WithMaxSteps(1000)},
		{"SUM(A1:B3)", calc.WithMaxSteps(4)},
		// Exponential work from a lambda that calls itself twice.
		{"LET(f,LAMBDA(g,n,IF(n=0,0,g(g,n-1)+g(g,n-1))),f(f,60))", calc.WithMaxSteps(100000)},
	} {
		var opts []calc.EvalOption
		if tc.opt != nil {
			opts = append(opts, tc.opt)
		}
		if err := evalErr(t, b, tc.formula, opts...); !errors.Is(err, calc.ErrLimit) {
			t.Errorf("%s: %v", tc.formula, err)
		}
	}
	// Recursion without end is a formula error, not a failure.
	f := "LET(f,LAMBDA(g,g(g)),f(f))"
	if got := evalText(t, nil, calc.Cell{}, f); got != "#NUM!" {
		t.Errorf("%s = %s", f, got)
	}
	if got := evalText(t, b, calc.Cell{}, "factr(5)", calc.WithMaxRecursion(3)); got != "#NUM!" {
		t.Error("MaxRecursion:", got)
	}
	// Text longer than a cell holds is never built.
	long := `"` + strings.Repeat("x", 20000) + `"`
	if got := evalText(t, nil, calc.Cell{}, "LEN("+long+"&"+long+")"); got != "32767" {
		t.Error("text length:", got)
	}
	if got := evalText(t, nil, calc.Cell{}, "CONCAT("+long+","+long+")"); got != "#CALC!" {
		t.Error("text length:", got)
	}
}

func TestEvalDepthOfBuiltTree(t *testing.T) {
	var n calc.Node = &calc.NumberLit{Value: 1}
	for range 1 << 20 {
		n = &calc.UnaryNode{Op: calc.OpNegate, X: n}
	}
	_, err := calc.NewEvaluator(nil).Eval(context.Background(), &calc.Formula{Root: n}, calc.Cell{})
	if !errors.Is(err, calc.ErrLimit) {
		t.Error(err)
	}
}

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r := calc.NewRegistry()
	_ = r.Register(calc.Function{Name: "STOP", Eval: func(*calc.Call, []calc.Value) calc.Value {
		cancel()
		return calc.Value{}
	}})
	f, _ := calc.Parse("STOP()+SUM(SEQUENCE(100000))")
	e := calc.NewEvaluator(nil, calc.WithFunctions(r))
	if _, err := e.Eval(ctx, f, calc.Cell{}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if _, err := e.Eval(ctx, f, calc.Cell{}); !errors.Is(err, context.Canceled) {
		t.Error("already cancelled:", err)
	}
}

func TestConcurrentEval(t *testing.T) {
	b := &grid{}
	b.put("A1", 2)
	b.Cells(calc.Area{}, nil) // build the index before sharing
	f, _ := calc.Parse("SUM(MAP(SEQUENCE(20),LAMBDA(x,x*A1)))")
	e := calc.NewEvaluator(b)
	for range 8 {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			for range 100 {
				if v, err := e.Eval(context.Background(), f, calc.Cell{}); err != nil || v.Num() != 420 {
					t.Error(v, err)
				}
			}
		})
	}
}

func describe(parts ...any) string { return fmt.Sprintln(parts...) }

// Function names are good names: Rate in a formula is a dependency.
func TestPrecedentsNamedLikeFunctions(t *testing.T) {
	for formula, want := range map[string]int{"PMT(Rate,10,Price)": 2, "MAP(A1:A2,COUNT)": 1, "BYROW(Rate,SUM)": 1} {
		f, err := calc.Parse(formula)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(f.Precedents()); got != want {
			t.Errorf("%s: %d precedents, want %d", formula, got, want)
		}
	}
}

// A range of two operands that would read as one reference once joined keeps
// them apart, so that what prints means what was read.
func TestFormatRangeOfOperands(t *testing.T) {
	for text, want := range map[string]string{
		// Two names, not columns or rows.
		"A: a": "A :a", "A :B": "A :B", "Sheet1!A : B": "Sheet1!A :B", "a. : b": "a. :b",
		"x+A : B": "x+A :B", "-A : a": "-A :a", "start : A : B": "start:A :B", "1 : 2": "1 :2",
		// Not one reference to two sheets.
		"A1 : x!B2": "A1 :x!B2", "$A$1 : x!B2": "$A$1:x!B2", "A : B!C3": "A :B!C3", "TRUE : x!A1": "TRUE :x!A1",
		"1.5 : x": "1.5:x",
		// Nothing to keep apart.
		"A1 : B2": "A1:B2", "A:B": "A:B", "A.:.B": "A.:.B", "1:2": "1:2",
		"total : x": "total:x", "A1 : INDEX(B:B,3)": "A1:INDEX(B:B,3)", "A1 : B": "A1:B", "Jan:Feb!A1": "Jan:Feb!A1",
	} {
		f, err := calc.Parse(text)
		if err != nil {
			t.Errorf("%q: %v", text, err)
			continue
		}
		printed := f.Format()
		if printed != want {
			t.Errorf("%q prints %q, want %q", text, printed, want)
		}
		// The R1C1 form tells references from names, and sheets from cells.
		again, err := calc.Parse(printed)
		if err != nil {
			t.Errorf("%q prints %q: %v", text, printed, err)
			continue
		}
		origin := calc.R1C1(calc.Cell{Row: 5, Column: 5})
		if a, b := f.Format(origin), again.Format(origin); a != b {
			t.Errorf("%q prints %q, which reads %q instead of %q", text, printed, b, a)
		}
	}
}
