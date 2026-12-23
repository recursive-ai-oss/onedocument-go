package calc_test

import (
	"math"
	"strconv"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

// hiddenBook hides row 2 by hand and row 3 by a filter, and marks A5 as a
// subtotal.
type hiddenBook struct{ *book }

func (hiddenBook) RowHidden(_ string, row int) (bool, bool) { return row == 2, row == 3 }
func (hiddenBook) IsSubtotal(c calc.Cell) bool              { return c.Column == 1 && c.Row == 5 }

func TestSubtotalAndAggregate(t *testing.T) {
	// A1:A6 = 1, 2, 4, 8, 16, #DIV/0!
	b := table(row{1}, row{2}, row{4}, row{8}, row{16}, row{calc.ErrorDiv0})
	for formula, want := range map[string]string{
		`SUBTOTAL(9,A1:A5)`:                    "11",
		`SUBTOTAL(109,A1:A5)`:                  "9",
		`SUBTOTAL(2,A1:A6)`:                    "3",
		`SUBTOTAL(3,A1:A6)`:                    "4",
		`SUBTOTAL(9,A1:A6)`:                    "#DIV/0!",
		`SUBTOTAL(1,A1,A4)`:                    "4.5",
		`SUBTOTAL(12,A1:A5)`:                   "#VALUE!",
		`SUBTOTAL(9,{1,2})`:                    "#VALUE!",
		`SUM(SUBTOTAL({4,5},A1:A5))`:           "9",
		`AGGREGATE(9,4,A1:A5)`:                 "27",
		`AGGREGATE(9,0,A1:A5)`:                 "11",
		`AGGREGATE(9,5,A1:A5)`:                 "25",
		`AGGREGATE(9,6,A1:A6)`:                 "27",
		`AGGREGATE(9,4,A1:A6)`:                 "#DIV/0!",
		`AGGREGATE(14,6,A1:A6,2)`:              "8",
		`AGGREGATE(15,6,A1:A6,{1,2})`:          "{1,2}",
		`AGGREGATE(12,7,A1:A6)`:                "8",
		`AGGREGATE(14,6,1/{1,0,2},1)`:          "1",
		`AGGREGATE(9,4,{1,2})`:                 "#VALUE!",
		`AGGREGATE(14,4,A1:A5)`:                "#VALUE!",
		`AGGREGATE(20,4,A1:A5)`:                "#VALUE!",
		`RANK(8,A1:A5)`:                        "2",
		`RANK.EQ(8,A1:A5,1)`:                   "4",
		`RANK.AVG(2,(A1:A2,A2))`:               "1.5",
		`RANK(3,A1:A5)`:                        "#N/A",
		`RANK(1,{1,2})`:                        "#VALUE!",
		`ROUND(FORECAST.ETS(8,A1:A5,A1:A5),9)`: "#NUM!",
	} {
		if got := evalText(t, hiddenBook{b}, calc.Cell{Sheet: "Sheet1", Row: 20, Column: 3}, formula); got != want {
			t.Errorf("%s = %s, want %s", formula, got, want)
		}
	}
}

// A straight line and a repeating season on one are forecast exactly.
func TestForecastETS(t *testing.T) {
	for formula, want := range map[string]string{
		`ROUND(FORECAST.ETS(12,{2,4,6,8,10,12,14,16,18,20},SEQUENCE(1,10)),6)`: "24",
		`FORECAST.ETS(3,{2,4,6,8,10},SEQUENCE(1,5))`:                           "6",
		`FORECAST.ETS(0,{2,4,6},{1,2,3})`:                                      "#NUM!",
		`FORECAST.ETS(4,{2,4,6},{1,2})`:                                        "#N/A",
		`FORECAST.ETS(4,{2,4,6},{1,2,3},-1)`:                                   "#NUM!",
		// Seasons of four with a trend of 1 a step.
		`FORECAST.ETS.SEASONALITY(SEQUENCE(1,16)+MOD(SEQUENCE(1,16),4)*10,SEQUENCE(1,16))`:         "4",
		`ROUND(FORECAST.ETS(18,SEQUENCE(1,16)+MOD(SEQUENCE(1,16),4)*10,SEQUENCE(1,16)),6)`:         "38",
		`ROUND(FORECAST.ETS.CONFINT(18,SEQUENCE(1,16)+MOD(SEQUENCE(1,16),4)*10,SEQUENCE(1,16)),6)`: "0",
		`FORECAST.ETS.SEASONALITY({1,2,3,4,5,6},{1,2,3,4,5,6})`:                                    "0",
		// The first of each month is one step, whatever its length.
		`ROUND(FORECAST.ETS(DATE(2020,7,1),{1,2,3,4,5},DATE(2020,{1,2,3,4,5},1)),6)`: "7",
		// Duplicates are joined, here by their sum, and gaps interpolated.
		`ROUND(FORECAST.ETS(6,{1,1,2,4,5},{1,2,2,4,5},0,1,7),0)>0`: "TRUE",
		`FORECAST.ETS.STAT({2,4,6,8},{1,3,5,7},8)`:                 "2",
		`ROUND(FORECAST.ETS.STAT({2,4,6,8},{1,2,3,4},7),9)`:        "0",
		`FORECAST.ETS.STAT({2,4,6,8},{1,2,3,4},9)`:                 "#NUM!",
	} {
		if got := evalText(t, nil, calc.Cell{}, formula); got != want {
			t.Errorf("%s = %s, want %s", formula, got, want)
		}
	}
}

func TestRandomSeed(t *testing.T) {
	at := calc.Cell{Sheet: "Sheet1", Row: 1, Column: 1}
	draw := func(at calc.Cell, seed uint64) string {
		return evalText(t, nil, at, "RAND()&\" \"&RAND()", calc.WithRandomSeed(seed))
	}
	first := draw(at, 1)
	if first != draw(at, 1) {
		t.Error("the same seed and cell give other numbers")
	}
	if first == draw(at, 2) || first == draw(calc.Cell{Sheet: "Sheet1", Row: 2, Column: 1}, 1) {
		t.Error("another seed or cell gives the same numbers")
	}
	if got := evalText(t, nil, at, "LET(a,RAND(),b,RAND(),AND(a<>b,a>=0,a<1))"); got != "TRUE" {
		t.Error("two draws:", got)
	}
	for i := range 100 {
		v := evalText(t, nil, at, "RANDBETWEEN(2,4)", calc.WithRandomSeed(uint64(i)))
		if n, err := strconv.ParseFloat(v, 64); err != nil || n < 2 || n > 4 || n != math.Trunc(n) {
			t.Fatal("RANDBETWEEN(2,4) =", v)
		}
	}
}
