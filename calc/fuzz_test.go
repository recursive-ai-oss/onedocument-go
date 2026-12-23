package calc_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"=SUM(A1:B2,$C$3)*-2%", `"a""b"&'My Sheet'!A:A`, "{1,-2;\"x\",#N/A}", "Table1[[#This Row],[a'[b]]:[c]]+[@d]",
		"[1]Sheet1:Sheet2!R1C1", `'C:\p\[b.xlsx]S 1'!A1#`, "LET(_xlpm.x,1,LAMBDA(_xlpm.y,[z],y)(x))", "_xlfn.SINGLE(A1.:.B2) 1:3",
		"{=A1+@B:B}", "a.b.c+\u201cq\u201d", "R[-1]C[2]:R3C+RC", "((A1,B2))", "f()()(,)",
		// One input per limit of the parser: nesting and length.
		"((((((((((((((((((((((((((((((((((((((((((((((((((((((((((((((((((1", "--------------------------------------------------1",
		"N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(N(1",
	} {
		f.Add(s)
	}
	// Text that has more than one reading, or is easy to print wrongly.
	for _, s := range []string{
		"-A1:B2", "(A1):(B2)", "A1 :(B2)", "A1%%", "SUM (A1)", "A1 (B1)", "a b c", "Sheet1!A1:Sheet1!B2", "A1:B2:C3 D4",
		"A:A:B:B", "1:1:2", "'TRUE'!A1", "'1'!A1", "x!y", "[1]!a", "{-0}", "1.:.3", "@@A1#", "A1#%", "-@A1", "T[ ]", "T[[#All]]",
		"T[[a]]", "T[@ [x]]", "f(1)(2)", "(a)(2)", "x (1)", "LET (a,1,a)", "1<>-2", "_xlfn._xlws.SORT(A1)", "_xlfn.SINGLE()",
		"_xlfn.SINGLE(,)", "_xlfn.ANCHORARRAY(1+2)", "_xlfn.SINGLE(A1:B2 C3)^2", "_xlpm.a+_xlop.b", "'a''b'!#REF!", "R1C1!A1",
		"é!A1", "1E-30+1E308+1E21", "LAMBDA([a],a)", "A1.:B2.", "a.:b", "TRUE()", "A1!B2", "LOG10(A1)", "AAAA1+A1048577",
	} {
		f.Add(s)
	}
	origin := calc.R1C1(calc.Cell{Row: 3, Column: 3})
	limits := []calc.ParseOption{calc.WithMaxLength(4096), calc.WithMaxDepth(64)}
	modes := []struct {
		parse  []calc.ParseOption
		format []calc.FormatOption
	}{
		{limits, []calc.FormatOption{calc.Stored()}},
		{limits, nil},
		{append(slices.Clone(limits), calc.WithTemplates()), []calc.FormatOption{calc.Stored()}},
		{append(slices.Clone(limits), origin), []calc.FormatOption{calc.Stored(), origin}},
	}
	f.Fuzz(func(t *testing.T, text string) {
		for _, mode := range modes {
			formula, err := calc.Parse(text, mode.parse...)
			if err != nil {
				var syntax *calc.SyntaxError
				if errors.As(err, &syntax) {
					if syntax.Offset < 0 || syntax.Offset > len(text) {
						t.Fatalf("offset %d outside %q", syntax.Offset, text)
					}
				} else if !errors.Is(err, calc.ErrLimit) {
					t.Fatal(err)
				}
				continue
			}
			// What prints must parse, and printing must then be stable.
			printed := formula.Format(mode.format...)
			again, err := calc.Parse(printed, mode.parse...)
			if errors.Is(err, calc.ErrLimit) {
				continue
			}
			if err != nil {
				t.Fatalf("%q prints %q: %v", text, printed, err)
			}
			if second := again.Format(mode.format...); second != printed {
				t.Fatalf("%q prints %q then %q", text, printed, second)
			}
			formula.Shift(1, -1)
			formula.Adjust("s", calc.DeleteRows{Sheet: "s", Row: 2, Count: 2})
			formula.Precedents()
		}
	})
}

func FuzzEval(f *testing.F) {
	for _, s := range []string{
		"SUM(A1:B3)*2", "MAP(A1:A3,LAMBDA(x,x&\"%\"))", "INDEX(SEQUENCE(3,3),2)", "FILTER(A:A,A:A>1)", "\"1/2/2020\"+\"$5\"",
		"REDUCE(0,A1:B2,SUM)", "LET(a,{1;2},a*TRANSPOSE)",
		"LINEST(B1:B3,A1:A3,,TRUE)", "FORECAST.ETS(9,A1:A3,B1:B3)", "BESSELK(1E-9,1E7)+BESSELI(700,9)", "MUNIT(9999)", "BINOM.DIST.RANGE(1E9,0.5,0,1E9)",
		"GAMMA.INV(0.5,1E300,1E300)+F.INV(0.5,1E10,1E10)", "IMPRODUCT(\"1+i\",A1:B3)", "ROMAN(3999)&CONVERT(1,\"kibit\",\"byte\")", "AGGREGATE(14,6,A:A,{1,2})", "Sales[@Price]+SUM(Sheet1:Sheet3!A1)", "factr(10)", "MATCH(\"*b\",D:D,0)",
		"IF({1,0},A1:A3,1/0)", "CHOOSE({1,2},A1,B1:B3)", "SUMIFS(B:B,A:A,\"<>a*\",B1:B1048576,\">=1\")+COUNTIF(A:A,A1:A3)", "A1.:.C9 @B:B", "DATE(99999,99999,99999)",
		"XLOOKUP(2,A1:A3,B1:C3,,2,-1)", "VLOOKUP({1;2},A1:B3,2,FALSE)", "XMATCH(\"*?~\",D:D,1,-2)", "LOOKUP(2,A:A,B1)",
		"TEXTSPLIT(\"a,b;c\",{\",\",\"\"},\";\",1,1,{1,2})", "TEXTBEFORE(C1,\"x\",-2,1,1,A1)", "SEARCH(\"~*a*?\",C1,9)",
		"MID(\"\U0001F600ab\",2,9)&REPLACE(C1,9,9,9)&SUBSTITUTE(C1,\"t\",REPT(C1,9999))", "TEXT(A1,C1)&FIXED(B1,-99)&DOLLAR(1,127)",
		"NUMBERVALUE(\"1.2,3%%%\",\",\",\".\")&BAHTTEXT(1E+99)&ASC(C1)&ENCODEURL(C1)", "OFFSET(A1,-9E99,{1,2},9E99)", "INDIRECT(\"R[-1]C:R1C1\",0)",
		"INDIRECT(C1)", "TRANSPOSE(A1:C3)", "CELL(\"width\",A:A)&CELL(\"address\",Sheet2!A1)&INFO(\"numfile\")",
		"SWITCH(A1,{1,2},B1,0)", "ADDRESS(1,1,4,0,C1)",
		"XIRR(A1:A3,B1:B3,-0.5)+IRR(A1:B3,1E9)+RATE(1E300,1,-1)+MIRR(A1:A3,-1,-1)", "CUMIPMT(1,1E15,1,1,1E15,0)",
		"VDB(1E300,0,1E300,0,1E300)+AMORDEGRC(1,1,1,0,1E300,1E-300)+DB(1,1E-300,1E300,1E299)",
		"YIELD(1,2958465,0.1,1E-300,100,4,1)+PRICE(0,2958465,1E300,0,1,4)+ACCRINT(1,2,2958465,1,1,4,1)",
		"ODDFYIELD(2,2958465,1,3,0,1E300,1,4)+ODDLPRICE(2,2958465,1,0,0,1,4,1)+COUPPCD(0,1,1,1)",
		"WORKDAY.INTL(1,1E300,\"0111111\",A:A)+NETWORKDAYS(0,2958465,A1:B3)+EDATE(0,1E300)+DATEDIF(0,2958465,\"yd\")",
		"DSUM(A1:B3,1,A1:B3)+DGET(A:B,\"x\",A1:A2)",
		// One input per limit of the evaluator: steps, array cells,
		// recursion and text length.
		"REDUCE(0,SEQUENCE(100000),LAMBDA(a,b,a+b))", "SEQUENCE(1000000,16000)", "LET(f,LAMBDA(g,g(g)),f(f))",
		"REDUCE(\"xxxxxxxxxxxxxxxx\",SEQUENCE(20),LAMBDA(a,b,a&a))",
		// Array, grouping and pattern functions.
		"SORT(UNIQUE(A1:B3),{1,2},-1)", "SORTBY(A1:A3,B1:B3,-1)", "TAKE(DROP(A:C,-1),2,-2)", "EXPAND(VSTACK(A1:B2,1),9,9,0)",
		"WRAPCOLS(TOCOL(A1:C3,3),2)", "CHOOSECOLS(HSTACK(A1:B2,C1),-1,1)", "TRIMRANGE(A:D,2,1)", "RANDARRAY(3,3,1,9,TRUE)",
		"SCAN(,A1:B3,SUM)", "BYCOL(A1:C3,LAMBDA(c,ROWS(c)))", "GROUPBY(A1:B9,C1:D9,HSTACK(SUM,PERCENTOF),3,-2,{-1,3})",
		"PIVOTBY(A1:A9,B1:C9,C1:C9,VSTACK(SUM,COUNT),,2,-2,-2,3,A1:A9,4)", "REGEXEXTRACT(A1:A3,\"(?<=a)(b+)\",2)",
		"REGEXREPLACE(\"aaaaaaaaaaaaaaaaaaaaaaaa!\",\"(a+)+$\",\"$1\",-1)",
	} {
		f.Add(s)
	}
	b := testBook()
	b.Cells(calc.Area{}, func(int, int, calc.Value) bool { return true })
	f.Fuzz(func(t *testing.T, text string) {
		formula, err := calc.Parse(text, calc.WithMaxLength(1024))
		if err != nil {
			return
		}
		b.read = b.read[:0]
		e := calc.NewEvaluator(b, calc.WithMaxSteps(20_000), calc.WithMaxArrayCells(1000), calc.WithMaxRecursion(32))
		v, err := e.Eval(context.Background(), formula, calc.Cell{Sheet: "Sheet1", Row: 2, Column: 3})
		if err != nil && !errors.Is(err, calc.ErrLimit) {
			t.Fatal(err)
		}
		if a := v.Array(); a != nil && a.Rows()*a.Columns() > 1000 && err == nil {
			// Arrays handed through from the resolver are within its size.
			t.Fatalf("%q: array of %d cells", text, a.Rows()*a.Columns())
		}
	})
}

func BenchmarkParse(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := calc.Parse(`IF(SUM(Sheet1!$A$1:B20)>100,"over "&TEXT(C3,"0.00"),ROUND(D4*1.2,2))`); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkScalarFormula(b *testing.B) {
	f, _ := calc.Parse("(1+2)*3^2-4/5>10")
	e := calc.NewEvaluator(nil)
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := e.Eval(ctx, f, calc.Cell{}); err != nil {
			b.Fatal(err)
		}
	}
}

// column is a resolver over a column of numbers.
type column []float64

func (c column) Cell(at calc.Cell) calc.Value {
	if at.Column == 1 && at.Row <= len(c) {
		return calc.NumberValue(c[at.Row-1])
	}
	return calc.Value{}
}

func (c column) Cells(a calc.Area, visit func(int, int, calc.Value) bool) {
	if a.Column1 > 1 {
		return
	}
	for row := a.Row1; row <= min(a.Row2, len(c)); row++ {
		if !visit(row, 1, calc.NumberValue(c[row-1])) {
			return
		}
	}
}

func BenchmarkSumRange(b *testing.B) {
	data := make(column, 100_000)
	for i := range data {
		data[i] = float64(i)
	}
	f, _ := calc.Parse("SUM(A:A)")
	e := calc.NewEvaluator(data)
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if v, err := e.Eval(ctx, f, calc.Cell{Column: 2}); err != nil || v.Num() != 4999950000 {
			b.Fatal(v, err)
		}
	}
}
