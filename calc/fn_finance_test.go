package calc_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/calc"
)

var financeDateDatabase = strings.Fields(`
	DATE TIME TODAY NOW DATEVALUE TIMEVALUE YEAR MONTH DAY HOUR MINUTE SECOND WEEKDAY WEEKNUM ISOWEEKNUM EDATE EOMONTH
	DAYS DAYS360 DATEDIF YEARFRAC NETWORKDAYS NETWORKDAYS.INTL WORKDAY WORKDAY.INTL
	FV PV PMT NPER RATE IPMT PPMT ISPMT CUMIPMT CUMPRINC EFFECT NOMINAL RRI PDURATION FVSCHEDULE NPV XNPV IRR XIRR MIRR
	DOLLARDE DOLLARFR SLN SYD DB DDB VDB AMORLINC AMORDEGRC
	COUPDAYBS COUPDAYS COUPDAYSNC COUPNCD COUPNUM COUPPCD PRICE YIELD DURATION MDURATION ACCRINT ACCRINTM DISC INTRATE
	RECEIVED PRICEDISC YIELDDISC PRICEMAT YIELDMAT TBILLPRICE TBILLYIELD TBILLEQ ODDFPRICE ODDFYIELD ODDLPRICE ODDLYIELD
	DSUM DAVERAGE DCOUNT DCOUNTA DGET DMAX DMIN DPRODUCT DSTDEV DSTDEVP DVAR DVARP`)

func show(t *testing.T, r calc.Resolver, formula string, opts ...calc.EvalOption) string {
	t.Helper()
	f, err := calc.Parse(formula)
	if err != nil {
		t.Fatal(err)
	}
	v, err := calc.NewEvaluator(r, opts...).Eval(context.Background(), f, calc.Cell{Row: 1, Column: 20})
	if err != nil {
		t.Fatal(formula, err)
	}
	if v.Kind() == calc.KindNumber {
		return fmt.Sprintf("%.10g", v.Num())
	}
	return v.String()
}

// Whatever the arguments, a function answers or reports a limit.
func TestFinanceDateDatabaseArguments(t *testing.T) {
	values := []string{"0", "1", "-1", "2", "4", "0.5", "100", "39000", "40000", "2958465", "1E300", "-1E300", "1E-300", "60", "",
		`""`, `"x"`, `"y"`, `"1/2/2020"`, `"0000001"`, "TRUE", "#N/A", "{1,2}", "{39000;40000}", "A1", "A1:B3", "A:A", "(A1,B2)"}
	g := &grid{}
	g.put("A1", "x")
	g.put("A2", 40000.0)
	g.put("B1", 39000.0)
	g.put("B3", -5.0)
	random := rand.New(rand.NewPCG(1, 2))
	evaluator := calc.NewEvaluator(g, calc.WithMaxSteps(100_000), calc.WithMaxArrayCells(1000))
	for _, name := range financeDateDatabase {
		function, ok := calc.NewRegistry().Lookup(name)
		if !ok {
			t.Errorf("%s is not registered", name)
			continue
		}
		for range 400 {
			args := make([]string, function.MinArgs+random.IntN(function.MaxArgs-function.MinArgs+1))
			for i := range args {
				args[i] = values[random.IntN(len(values))]
			}
			formula := name + "(" + strings.Join(args, ",") + ")"
			f, err := calc.Parse(formula)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := evaluator.Eval(context.Background(), f, calc.Cell{Row: 5, Column: 5}); err != nil && !errors.Is(err, calc.ErrLimit) {
				t.Fatal(formula, err)
			}
		}
	}
}

// What the recorded answers do not reach: the 1904 date system, ranges given
// to the functions that refuse them, long schedules and negative rates.
func TestFinanceAndDates(t *testing.T) {
	g := &grid{}
	g.put("A1", 39448.0)
	g.put("A2", 39813.0)
	g.put("B1", -100.0)
	g.put("B2", 50.0)
	clock := calc.WithClock(func() time.Time { return time.Date(2024, 3, 5, 18, 0, 0, 0, time.UTC) })
	for _, test := range []struct{ formula, want, in1904 string }{
		{"TODAY()", "45356", "43894"},
		{"NOW()-TODAY()", "0.75", "0.75"},
		{"DATE(2020,1,1)", "43831", "42369"},
		{"YEAR(0)&\"-\"&MONTH(0)&\"-\"&DAY(0)", `"1900-1-0"`, `"1904-1-1"`},
		{"WEEKDAY(1)", "1", "7"},
		{"EOMONTH(0,1)", "59", "59"},
		{"EDATE(A1:A2,1)", "#VALUE!", "#VALUE!"},
		{"SUM(EDATE({39448,39813},1))", "79323", "79323"},
		{"WORKDAY(39448,100000)-39448", "140000", "140000"},
		{"NETWORKDAYS(39448,WORKDAY(39448,100000))", "100001", "100001"},
		{"XIRR(B1:B2,A1:A2)", "-0.499999997", "-0.499999997"},
		{"IRR({-100,50})", "-0.5", "-0.5"},
		{"PMT(0,0,1)", "#NUM!", "#NUM!"},
	} {
		if got := show(t, g, test.formula, clock); got != test.want {
			t.Errorf("%s = %s, want %s", test.formula, got, test.want)
		}
		if got := show(t, g, test.formula, clock, calc.WithDate1904()); got != test.in1904 {
			t.Errorf("%s in 1904 = %s, want %s", test.formula, got, test.in1904)
		}
	}
}

// formulas is a grid that also knows the formulas of its cells.
type formulas struct {
	*grid
	text map[calc.Cell]string
}

func (f formulas) Formula(c calc.Cell) (string, bool) {
	s, ok := f.text[calc.Cell{Row: c.Row, Column: c.Column}]
	return s, ok
}

func TestDatabaseComputedCriteria(t *testing.T) {
	g := &grid{}
	for address, v := range map[string]any{
		"A1": "Item", "B1": "Price", "A2": "nut", "B2": 2.0, "A3": "bolt", "B3": 8.0, "A4": "nail", "B4": 5.0,
		// D2 holds =B2>E$1, which is FALSE for the first record.
		"D2": false, "E1": 4.0,
	} {
		g.put(address, v)
	}
	book := formulas{g, map[calc.Cell]string{{Row: 2, Column: 4}: "=B2>E$1"}}
	for _, test := range []struct{ formula, want string }{
		{"DSUM(A1:B4,\"price\",D1:D2)", "13"},
		{"DCOUNT(A1:B4,,D1:D2)", "2"},
		{"DCOUNTA(A1:B4,,D1:D2)", "2"},
	} {
		if got := show(t, book, test.formula); got != test.want {
			t.Errorf("%s = %s, want %s", test.formula, got, test.want)
		}
	}
	// Without the formulas the cell's own value applies to every record.
	if got := show(t, g, "DSUM(A1:B4,2,D1:D2)"); got != "0" {
		t.Errorf("by value = %s, want 0", got)
	}
}

// The database functions take the records that meet the criteria range: here
// those whose Item begins with "n".
func Example_databaseFunctions() {
	fmt.Println(evaluate(`DSUM({"Item","Price";"nut",2;"bolt",8;"nail",5},"Price",{"Item";"n"})`))
	// Output: 7
}

// The financial and date functions follow Excel.
func Example_financialFunctions() {
	fmt.Printf("%.2f\n", evaluate("PMT(0.08/12,10,10000)").Num())
	fmt.Println(evaluate("WORKDAY(DATE(2024,12,20),3,DATE(2024,12,25))-DATE(2024,12,20)"))
	// Output:
	// -1037.03
	// 6
}
