package calc_test

import (
	"fmt"
	"testing"
)

type formulaTest struct{ formula, want string }

// check evaluates formulas over a sheet holding 1, 2 and 3 in A1:A3.
func check(t *testing.T, tests []formulaTest) {
	t.Helper()
	for _, tt := range tests {
		if got := evaluate(tt.formula).String(); got != tt.want {
			t.Errorf("%s = %s, want %s", tt.formula, got, tt.want)
		}
	}
}

func TestArrayFunctions(t *testing.T) {
	check(t, []formulaTest{
		{`ROWS(TAKE(C:C,-5))`, `5`},
		{`ROWS(C1:TAKE(C:C,-1))`, `1048576`},
		{`SUM(DROP(A:A,1))`, `5`},
		{`SUM(A1:TAKE(A1:A3,2))`, `3`},
		{`ROWS(TRIMRANGE(A:A))`, `3`},
		{`ROWS(HSTACK(SUM,A1))`, `#VALUE!`},
		{`HSTACK(SUM,COUNT)`, `#CALC!`},
		{`BYROW(A1:A3,LAMBDA(r,ROWS(r:A3)))`, `{3;2;1}`},
		{`REDUCE(,{2,3,4},LAMBDA(a,v,a*v))`, `24`},
		{`SCAN(,{2,3,4},LAMBDA(a,v,a*v))`, `{2,6,24}`},
		{`SCAN(1,{2,3},LAMBDA(a,v,a*v))`, `{2,6}`},
		{`UNIQUE({1;0;1;0},,TRUE)`, `#CALC!`},
		{`SORTBY({"a","b","c"},{2,1,2},1,{1,2,3},-1)`, `{"b","c","a"}`},
	})
}

func TestGrouping(t *testing.T) {
	const two = `{"a","x";"a","y";"b","x";"b","y"},{1;2;3;4},SUM,0,`
	// Percentages of 1, 3 and 4 by two row and two column keys.
	const share = `PIVOTBY({"a";"a";"b"},{"x";"y";"x"},{1;3;4},PERCENTOF,,,,,,,`
	check(t, []formulaTest{
		// Sorting by value sorts every level by its totals.
		{`GROUPBY(` + two + `2,-3)`, `{"b","y",4;"b","x",3;"b","",7;"a","y",2;"a","x",1;"a","",3;"Grand Total","",10}`},
		{`GROUPBY(` + two + `0,-3,,1)`, `{"b","y",4;"b","x",3;"a","y",2;"a","x",1}`},
		{`GROUPBY(` + two + `0,-2)`, `{"a","y",2;"a","x",1;"b","y",4;"b","x",3}`},
		{`GROUPBY(` + two + `-2)`, `{"Grand Total","",10;"a","",3;"a","x",1;"a","y",2;"b","",7;"b","x",3;"b","y",4}`},
		{`GROUPBY(` + two + `2,,,1)`, `#VALUE!`},
		{`GROUPBY({"a";"a";"b"},{1;2;3},HSTACK(SUM,MAX))`, `{"","SUM","MAX";"a",3,2;"b",3,3;"Total",6,3}`},
		{`LET(f,VSTACK(SUM,MAX),GROUPBY({"a";"a";"b"},{1;2;3},f))`,
			`{"a","SUM",3;"a","MAX",2;"b","SUM",3;"b","MAX",3;"Total","SUM",6;"Total","MAX",3}`},
		// Detected headers are shown when there are several levels.
		{`GROUPBY({"r","s";"a","x";"b","y"},{"v";1;2},SUM)`, `{"r","s","v";"a","x",1;"b","y",2;"Total","",3}`},
		{share + `0)`, `{"","x","y","Total";"a",0.2,1,0.5;"b",0.8,"",0.5;"Total",1,1,1}`},
		{share + `1)`, `{"","x","y","Total";"a",0.25,0.75,1;"b",1,"",1;"Total",0.625,0.375,1}`},
		{share + `2)`, `{"","x","y","Total";"a",0.125,0.375,0.5;"b",0.5,"",0.5;"Total",0.625,0.375,1}`},
		{share + `3)`, `{"","x","y","Total";"a",0.25,0.75,1;"b",1,"",1;"Total",0.625,0.375,1}`},
		{share + `4)`, `{"","x","y","Total";"a",0.2,1,0.5;"b",0.8,"",0.5;"Total",1,1,1}`},
		{`PIVOTBY({"a";"b"},{"x";"y"},{1,2;3,4},SUM,0,0,,0)`, `{"","x","x","y","y";"a",1,2,"","";"b","","",3,4}`},
	})
}

func TestRegexFunctions(t *testing.T) {
	check(t, []formulaTest{
		{`REGEXEXTRACT("a1b22c333","\d+",1)`, `{"1","22","333"}`},
		{`REGEXEXTRACT("2026-12-21","(\d+)-(\d+)-(\d+)",2)`, `{"2026","12","21"}`},
		{`REGEXREPLACE("SoniaBrown","([A-Z][a-z]+)([A-Z][a-z]+)","$2, $1")`, `"Brown, Sonia"`},
		{`REGEXREPLACE("key=val","(?<k>\w+)=(?<v>\w+)","${v}:$k$$")`, `"val:key$"`},
		{`REGEXREPLACE("abc","b","$1")`, `#VALUE!`},
		{`REGEXREPLACE("aab","a*","-")`, `"--b-"`},
		{`REGEXREPLACE("a1a2a3","a","b",-1)`, `"a1a2b3"`},
		{`REGEXEXTRACT("price: $42","(?<=\$)\d+")`, `"42"`},
		{`REGEXEXTRACT("xyzzy","(.)\1")`, `"zz"`},
		{`REGEXTEST("aaaa","a++a")`, `FALSE`},
		{`REGEXTEST("abc","(?>a|ab)c")`, `FALSE`},
		{`REGEXEXTRACT("<a><b>","<.+?>")`, `"<a>"`},
		{`REGEXTEST("toto","^(?<s>to)\k<s>$")`, `TRUE`},
		{`REGEXTEST("((()))","^(\((?1)*\))$")`, `TRUE`},
		{`REGEXTEST("(()","^(\((?1)*\))$")`, `FALSE`},
		{`REGEXTEST("(1)","^(\()?\d(?(1)\))$")`, `TRUE`},
		{`REGEXTEST("(1","^(\()?\d(?(1)\))$")`, `FALSE`},
		{`REGEXEXTRACT("abc Été","\p{Lu}\p{L}+")`, `"Été"`},
		{`REGEXTEST("ÉTÉ","été",1)`, `TRUE`},
		{`REGEXTEST("A","(?i)a")`, `TRUE`},
		{`REGEXEXTRACT("foobar","foo\Kbar")`, `"bar"`},
		{`REGEXEXTRACT("ab","(a)|(b)",2)`, `{"a",#N/A}`},
		// A match that would take exponential time stops at the step limit.
		{`REGEXTEST("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa!","^(a|a)*$")`, `#VALUE!`},
	})
}

// Dynamic arrays, grouping and lambdas.
func Example_dynamicArrays() {
	fmt.Println(evaluate(`SORT(UNIQUE({"pear";"fig";"pear"}))`))
	fmt.Println(evaluate(`GROUPBY({"pear";"fig";"pear"},{1;2;3},SUM)`))
	fmt.Println(evaluate(`BYROW({1,2;3,4},SUM)`))
	// Output:
	// {"fig";"pear"}
	// {"fig",2;"pear",4;"Total",6}
	// {3;7}
}

// Patterns have the syntax of PCRE2.
func Example_regularExpressions() {
	fmt.Println(evaluate(`REGEXEXTRACT("a1b22","\d+",1)`))
	fmt.Println(evaluate(`REGEXREPLACE("Ada Lovelace","(\w+) (\w+)","$2, $1")`))
	// Output:
	// {"1","22"}
	// "Lovelace, Ada"
}
