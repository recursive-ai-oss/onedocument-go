package calc_test

import (
	"context"
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

// facts is a workbook that answers every optional question of the text,
// lookup and information functions.
type facts struct{ *book }

func (facts) Formula(c calc.Cell) (string, bool) {
	if c.Row == 1 && c.Column == 2 {
		return "=A1*10", true
	}
	return "", false
}

func (facts) CellStyle(c calc.Cell) calc.CellStyle {
	if c.Column == 2 {
		return calc.CellStyle{NumberFormat: "#,##0.00_);[Red](#,##0.00)", Width: 12.7, CustomWidth: true, Prefix: "^", Unlocked: true}
	}
	return calc.CellStyle{}
}

func (facts) FileName() (string, string)        { return `C:\Books\`, "Sales.xlsx" }
func (facts) Phonetic(calc.Cell) (string, bool) { return "guide", true }

func (facts) Service(_ calc.Cell, name string, args []calc.Value) (calc.Value, bool) {
	if name == "CUBEVALUE" {
		return calc.Value{}, false
	}
	return calc.TextValue(fmt.Sprint(name, len(args))), true
}

func (facts) PivotData(_ calc.Cell, table calc.Area, field string, items []calc.PivotItem) (calc.Value, bool) {
	if field != "Sales" {
		return calc.Value{}, false
	}
	return calc.NumberValue(float64(100*table.Row1 + len(items))), true
}

func TestFamilies(t *testing.T) {
	plain, full := testBook(), facts{testBook()}
	for _, c := range []struct {
		res           calc.Resolver
		formula, want string
	}{
		// Text is counted in UTF-16 units.
		{plain, "LEN(\"a\U0001F600b\")", "4"},
		{plain, "MID(\"a\U0001F600b\",4,1)", `"b"`},
		{plain, "FIND(\"b\",\"a\U0001F600b\")", "4"},
		{plain, "SEARCH(\"B\",\"a\U0001F600b\")", "4"},
		{plain, `SEARCH("b?d*f","abcdefg")`, "2"},
		{plain, "CHAR(128)&CODE(\"€\")&CODE(\"\u4e00\")", `"€12863"`},
		{plain, `UNICHAR(55296)`, "#N/A"},
		{plain, `REPT("ab",20000)`, "#VALUE!"},
		{plain, `SUBSTITUTE("aaaa","a",REPT("b",9000))`, "#VALUE!"},
		{plain, `ENCODEURL("a b/é~")`, `"a%20b%2F%C3%A9~"`},
		{plain, `BAHTTEXT(1000021.25)`, `"หนึ่งล้านยี่สิบเอ็ดบาทยี่สิบห้าสตางค์"`},
		{plain, `ASC("ＡＢ１　ガ。")`, `"AB1 ｶﾞ｡"`},
		{plain, `FIXED(1234.567,-2)&"/"&DOLLAR(-1234.5,-1)`, `"1,200/($1,230)"`},
		{plain, `TEXTAFTER("a-b-c","-",-1)`, `"c"`},
		{plain, `ARRAYTOTEXT(TRANSPOSE({1,2;3,4}),1)`, `"{1,3;2,4}"`},
		{plain, `ARRAYTOTEXT(TEXTSPLIT("a=1;b","=",";"),1)`, `"{""a"",""1"";""b"",#N/A}"`},

		// The name of a table is its data, and only SUBTOTAL takes a
		// reference across sheets.
		{plain, `ROWS(Sales)`, "3"},
		{plain, `AGGREGATE(9,4,Sheet1:Sheet3!A1)`, "#VALUE!"},
		{plain, `SUBTOTAL(9,Sheet1:Sheet3!A1)`, "1101"},

		// A tie falls short, and 1/b is read at 15 digits.
		{plain, `BINOM.INV(5,0.5,0.5)`, "3"},
		{plain, `ROUND((-8)^0.333333333333333,9)`, "-2"},
		{plain, `(-8)^0.333333333`, "#NUM!"},
		{plain, `CHISQ.INV.RT(0.5,1E+11)`, "99999999999.3333"},
		{plain, `CHISQ.INV(0.5,1E+11)`, "#NUM!"},

		// Lookups and references.
		{plain, `SUM(XLOOKUP(2,A1:A3,A1:B3))`, "22"},
		{plain, `SUM(XLOOKUP(1,A1:A3,B1:B3):XLOOKUP(3,A1:A3,B1:B3))`, "60"},
		{plain, `SUM(OFFSET(A1,0,0,-1,1),OFFSET(B3,0,0,-3))`, "61"},
		{plain, `OFFSET(A1,-1,0)`, "#REF!"},
		{plain, `SUM(INDIRECT("data"),INDIRECT("Sales[Price]"),INDIRECT("A1#"))`, "42"},
		{plain, `INDIRECT("Sheet9!A1")`, "#REF!"},
		{plain, `ADDRESS(5,6,4,TRUE,"Jan 2")`, `"'Jan 2'!F5"`},
		{plain, `GETPIVOTDATA("Sales",A1)`, "#REF!"},
		{full, `GETPIVOTDATA("Sales",A2,"Region","East")`, "201"},
		{full, `GETPIVOTDATA("Cost",A2)`, "#REF!"},

		// Information.
		{plain, `ISFORMULA(B1)`, "FALSE"},
		{full, `ISFORMULA(B1:B2)`, "{TRUE;FALSE}"},
		{full, `FORMULATEXT(B1)`, `"=A1*10"`},
		{full, `FORMULATEXT(A1)`, "#N/A"},
		{plain, `SHEET(Sheet3!A1)&SHEET("sheet2")&SHEET("Sales")&SHEETS(Sheet1:Sheet3!A1)`, `"3213"`},
		{full, `CELL("format",B1)&CELL("color",B1)&CELL("parentheses",B1)&CELL("prefix",B1)&CELL("protect",B1)`, `",2-10^0"`},
		{full, `CELL("width",B1)`, "{12,FALSE}"},
		{full, `CELL("contents",B1)&CELL("type",B1)&CELL("type",C1)&CELL("type",Z9)`, `"10vlb"`},
		{full, `CELL("filename",A1)`, `"C:\Books\[Sales.xlsx]Sheet1"`},
		{full, `CELL("address",Sheet2!B3)`, `"[Sales.xlsx]Sheet2!$B$3"`},
		{full, `INFO("directory")&INFO("numfile")&INFO("recalc")`, `"C:\Books\3Automatic"`},
		{full, `PHONETIC(C1)`, `"guide"`},

		// Services give Excel's offline answer unless the resolver has one.
		{plain, `WEBSERVICE("https://example.com")`, "#VALUE!"},
		{plain, `FILTERXML("<a><b>2</b><b>x</b></a>","//b")`, `{2;"x"}`},
		{plain, `FILTERXML("<a/>","//b")`, "#VALUE!"},
		{plain, `FILTERXML("<a/>","count(/a)")`, "#VALUE!"},
		{plain, `RTD("p","","t")`, "#N/A"},
		{plain, `TRANSLATE("cat","en","fr")`, "#CONNECT!"},
		{plain, `STOCKHISTORY("X",1)`, "#CONNECT!"},
		{plain, `CUBEVALUE("c","m")`, "#NAME?"},
		{full, `WEBSERVICE("https://example.com")`, `"WEBSERVICE1"`},
		{full, `CUBEVALUE("c","m")`, "#NAME?"},
	} {
		if got := evalText(t, c.res, calc.Cell{Sheet: "Sheet1", Row: 5, Column: 7}, c.formula); got != c.want {
			t.Errorf("%s = %s, want %s", c.formula, got, c.want)
		}
	}
}

// keys is a sheet with the numbers 1 to n down column A and ten times each in
// column B. It counts what is read.
type keys struct {
	n, read int
	changed map[int]float64
	cache   calc.LookupCache
}

func (k *keys) value(row, col int) calc.Value {
	if row > k.n || col > 2 {
		return calc.Value{}
	}
	k.read++
	if v, ok := k.changed[row]; ok && col == 1 {
		return calc.NumberValue(v)
	}
	return calc.NumberValue(float64(row * (1 + 9*(col-1))))
}

func (k *keys) Cell(c calc.Cell) calc.Value { return k.value(c.Row, c.Column) }

func (k *keys) Cells(a calc.Area, visit func(int, int, calc.Value) bool) {
	for row := a.Row1; row <= min(a.Row2, k.n); row++ {
		for col := a.Column1; col <= min(a.Column2, 2); col++ {
			if !visit(row, col, k.value(row, col)) {
				return
			}
		}
	}
}

type cachedKeys struct{ *keys }

func (k cachedKeys) LookupCache() *calc.LookupCache { return &k.cache }

func TestLookupsReadLittle(t *testing.T) {
	const n = 100_000
	at := calc.Cell{Row: 1, Column: 4}
	// No array of the range is ever built.
	small := calc.WithMaxArrayCells(100)

	k := &keys{n: n}
	for _, formula := range []string{
		`VLOOKUP(70000,A:B,2)`, `MATCH(70000,A:A)*10`, `XLOOKUP(70000,A:A,B:B,,0,2)`, `LOOKUP(70000,A:A,B:B)`,
	} {
		k.read = 0
		if got := evalText(t, k, at, formula, small); got != "700000" {
			t.Fatal(formula, got)
		}
		// The last is found by one pass to find the end of the column.
		if k.read > 3*n {
			t.Error(formula, "read", k.read)
		}
	}

	// Many exact lookups in one formula read the column about twice.
	k.read = 0
	lifted := `MATCH({99999;99998;99997;99996;99995;99994;99993;99992},A1:A100000,0)`
	if got := evalText(t, k, at, lifted, small); got != "{99999;99998;99997;99996;99995;99994;99993;99992}" {
		t.Fatal(got)
	}
	if k.read > 2*n+100 {
		t.Error("lifted lookups read", k.read)
	}

	// With a cache, so do lookups of separate formulas.
	look := func(want int, result string) {
		t.Helper()
		if got := evalText(t, cachedKeys{k}, at, fmt.Sprintf("MATCH(%d,A1:A100000,0)", want), small); got != result {
			t.Fatal(want, got)
		}
	}
	look(n, "100000")
	look(n, "100000")
	k.read = 0
	for i := range 100 {
		look(n-i, fmt.Sprint(n-i))
	}
	if k.read > 200 {
		t.Error("indexed lookups read", k.read)
	}
	// A change the cache is told of is seen.
	k.changed = map[int]float64{5: -1}
	k.cache.Invalidate(calc.Cell{Row: 5, Column: 1})
	look(-1, "5")
	look(-1, "5")
	k.changed = nil
	k.cache.Reset()
	look(-1, "#N/A")

	if _, err := calc.NewEvaluator(k, calc.WithMaxSteps(1000)).Eval(context.Background(), parsed(t, "MATCH(-1,A:A,0)"), at); err == nil {
		t.Error("a lookup ignored the step limit")
	}
}

func parsed(t *testing.T, text string) *calc.Formula {
	t.Helper()
	f, err := calc.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	return f
}
