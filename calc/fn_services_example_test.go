package calc_test

import (
	"context"
	"fmt"

	"recursiveai.org/go/onedocument/calc"
)

// prices is a workbook that shares lookup indexes between formulas and
// answers one kind of service function.
type prices struct {
	codes   []string
	lookups calc.LookupCache
}

func (p *prices) Cell(c calc.Cell) calc.Value {
	if c.Column == 1 && c.Row <= len(p.codes) {
		return calc.TextValue(p.codes[c.Row-1])
	}
	return calc.Value{}
}

func (p *prices) Cells(a calc.Area, visit func(int, int, calc.Value) bool) {
	for row := a.Row1; row <= min(a.Row2, len(p.codes)) && a.Column1 == 1; row++ {
		if !visit(row, 1, p.Cell(calc.Cell{Row: row, Column: 1})) {
			return
		}
	}
}

func (p *prices) LookupCache() *calc.LookupCache { return &p.lookups }

func (p *prices) Service(_ calc.Cell, name string, args []calc.Value) (calc.Value, bool) {
	if name != "WEBSERVICE" {
		return calc.Value{}, false
	}
	return calc.TextValue("fetched by the caller: " + args[0].Str()), true
}

func Example_workbookServices() {
	book := &prices{codes: []string{"apple", "banana", "cherry"}}
	e := calc.NewEvaluator(book)
	show := func(text string) {
		f, err := calc.Parse(text)
		if err != nil {
			fmt.Println(err)
			return
		}
		v, err := e.Eval(context.Background(), f, calc.Cell{Row: 1, Column: 2})
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(v)
	}
	show(`XMATCH("b*",A:A,2)`)
	show(`WEBSERVICE("https://example.com/rate")`)
	show(`TRANSLATE("apple","en","fr")`)

	// Tell the cache when a cell changes.
	book.codes[1] = "blueberry"
	book.lookups.Invalidate(calc.Cell{Row: 2, Column: 1})
	show(`MATCH("blueberry",A:A,0)`)
	// Output:
	// 2
	// "fetched by the caller: https://example.com/rate"
	// #CONNECT!
	// 2
}

// report is a workbook that knows what its cells look like, which hold
// formulas, and what its pivot table shows.
type report struct{ *prices }

func (report) Formula(c calc.Cell) (string, bool) {
	return "=UPPER(\"apple\")", c.Row == 1 && c.Column == 1
}

func (report) CellStyle(calc.Cell) calc.CellStyle { return calc.CellStyle{NumberFormat: "0.00%"} }

func (report) FileName() (string, string) { return "/books/", "report.xlsx" }

func (report) Info(kind string) (calc.Value, bool) {
	return calc.TextValue("mac"), kind == "system"
}

func (report) Phonetic(calc.Cell) (string, bool) { return "ringo", true }

func (report) PivotData(_ calc.Cell, _ calc.Area, field string, items []calc.PivotItem) (calc.Value, bool) {
	return calc.NumberValue(42), field == "Sales" && len(items) == 1
}

func Example_workbookFacts() {
	e := calc.NewEvaluator(report{&prices{codes: []string{"APPLE"}}})
	for _, text := range []string{
		`FORMULATEXT(A1)`,
		`CELL("format",A1)`,
		`CELL("filename",A1)`,
		`INFO("system")`,
		`PHONETIC(A1)`,
		`GETPIVOTDATA("Sales",D1,"Region","East")`,
	} {
		f, err := calc.Parse(text)
		if err != nil {
			fmt.Println(err)
			return
		}
		v, err := e.Eval(context.Background(), f, calc.Cell{Row: 1, Column: 2})
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(v)
	}
	// Output:
	// "=UPPER(""apple"")"
	// "P2"
	// "/books/[report.xlsx]"
	// "mac"
	// "ringo"
	// 42
}

// FILTERXML reads the XML it is given; nothing is fetched.
func ExampleEvaluator_Eval_filterXML() {
	f, err := calc.Parse(`SUM(FILTERXML("<order><item qty='2'/><item qty='3'/></order>","//item/@qty"))`)
	if err != nil {
		fmt.Println(err)
		return
	}
	v, _ := calc.NewEvaluator(nil).Eval(context.Background(), f, calc.Cell{})
	fmt.Println(v.Num())
	// Output: 5
}
