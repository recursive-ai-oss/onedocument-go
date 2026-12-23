package calc_test

import (
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

func ExampleFormula_Qualify() {
	f, _ := calc.Parse("[@Price]*2")
	fmt.Println(f.Qualify("Sales").Format(calc.Stored()))
	// Output: Sales[[#This Row],[Price]]*2
}

// Excel stores a function passed by name as _xleta.NAME.
func TestFunctionPassedByName(t *testing.T) {
	for typed, stored := range map[string]string{
		"BYROW(A1:B2,SUM)":                       "_xlfn.BYROW(A1:B2,_xleta.SUM)",
		"REDUCE(0,A1:A3,sum)":                    "_xlfn.REDUCE(0,A1:A3,_xleta.SUM)",
		"GROUPBY(A1:A3,B1:B3,HSTACK(SUM,COUNT))": "_xlfn.GROUPBY(A1:A3,B1:B3,_xlfn.HSTACK(_xleta.SUM,_xleta.COUNT))",
		"MAP(Rate,COUNT)":                        "_xlfn.MAP(Rate,_xleta.COUNT)",
		"SUM(Rate,Total)":                        "SUM(Rate,Total)",
		"LET(f,SUM,f(A1:A2))":                    "_xlfn.LET(_xlpm.f,_xleta.SUM,_xlpm.f(A1:A2))",
		"LET(r,Rate,r*2)":                        "_xlfn.LET(_xlpm.r,Rate,_xlpm.r*2)",
		"BYROW(A1:B2,MyLambda)":                  "_xlfn.BYROW(A1:B2,MyLambda)",
	} {
		f, err := calc.Parse(typed)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Format(calc.Stored()); got != stored {
			t.Errorf("%s is stored as %s, want %s", typed, got, stored)
		}
		back, err := calc.Parse(stored)
		if err != nil {
			t.Fatal(err)
		}
		if got := back.Format(calc.Stored()); got != stored {
			t.Errorf("%s reads back as %s", stored, got)
		}
		if got := back.Format(); !strings.EqualFold(got, f.Format()) {
			t.Errorf("%s is shown as %s, want %s", stored, got, f.Format())
		}
	}
}
