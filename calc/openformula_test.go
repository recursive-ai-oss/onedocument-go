package calc_test

import (
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

func ExampleParseOpenFormula() {
	f, err := calc.ParseOpenFormula("of:=SUM([.A1:.B2];[$Sheet2.$C$3])")
	if err != nil {
		panic(err)
	}
	fmt.Println(f)
	fmt.Println(f.Format(calc.OpenFormula()), f.Portable())
	// Output:
	// SUM(A1:B2,Sheet2!$C$3)
	// SUM([.A1:.B2];[$Sheet2.$C$3]) true
}

func TestOpenFormulaBothWays(t *testing.T) {
	for _, c := range [][2]string{
		{"A1+$B$2", "[.A1]+[.$B$2]"},
		{"'It''s'!A1:B2", "[$'It''s'.A1:.B2]"},
		{"SUM(Sheet1:Sheet3!A1)", "SUM([$Sheet1.A1:$Sheet3.A1])"},
		{"SUM(A:A,1:3)", "SUM([.A:.A];[.1:.3])"},
		{"SUM(A1:B2 B1:C3)", "SUM([.A1:.B2]![.B1:.C3])"},
		{"SUM((A1,B2))", "SUM(([.A1]~[.B2]))"},
		{"SUM({1,2;3,4})", "SUM({1;2|3;4})"},
		{"{TRUE,FALSE}", "{TRUE();FALSE()}"},
		{"OR(TRUE(),FALSE())", "OR(TRUE();FALSE())"},
		{"STDEV.S(A1:A3)", "COM.MICROSOFT.STDEV.S([.A1:.A3])"},
		{"NORMSDIST(0)", "LEGACY.NORMSDIST(0)"},
		{"F.DIST(A1,2,3,1)", "FDIST([.A1];2;3;1)"},
		{"IF(A1,,#N/A)", "IF([.A1];;#N/A)"},
		{`A1&"a,b;""[.c]"`, `[.A1]&"a,b;""[.c]"`},
	} {
		f, err := calc.Parse(c[0])
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Format(calc.OpenFormula()); got != c[1] {
			t.Errorf("%s writes %s, want %s", c[0], got, c[1])
		}
		back, err := calc.ParseOpenFormula("of:=" + c[1])
		if err != nil {
			t.Errorf("%s: %v", c[1], err)
			continue
		}
		if got := back.Format(); got != f.Format() {
			t.Errorf("%s reads %s, want %s", c[1], got, f.Format())
		}
	}
	for _, bad := range []string{"SUM([.A1]", "[A1]", "[.A1", `"a`, "SUM([.A1],[.A2])", "A1+1", "['file:///x'#$S.A1]"} {
		if f, err := calc.ParseOpenFormula(bad); err == nil {
			t.Errorf("%s was read as %s", bad, f)
		}
	}
	if f, _ := calc.Parse("A1#"); f.Portable() {
		t.Error("a spill reference is called portable")
	}
}

func FuzzParseOpenFormula(f *testing.F) {
	for _, s := range []string{"of:=SUM([$Sheet1.A1:$Sheet3.B2];{1;2|3;4})", "of:=[$'a''b'.#REF!]~[.A:.A]", "of:==$$x!COM.MICROSOFT.FDIST(1;2;3)", "[.", "'", "#"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		x, err := calc.ParseOpenFormula(s)
		if err != nil {
			return
		}
		x.Format(calc.OpenFormula())
		x.Format(calc.Stored())
	})
}
