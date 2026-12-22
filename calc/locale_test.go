package calc_test

import (
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

func ExampleSeparators() {
	comma := calc.Separators{Decimal: ',', List: ';', Column: '\\', Row: ';'}
	f, err := calc.Parse(`SUM(1,5;{1\2;3\4})`, comma)
	if err != nil {
		panic(err)
	}
	fmt.Println(f.Format())
	fmt.Println(f.Format(comma))
	// Output:
	// SUM(1.5,{1,2;3,4})
	// SUM(1,5;{1\2;3\4})
}

func TestSyntaxProblems(t *testing.T) {
	for text, want := range map[string]calc.Problem{
		"1+": calc.UnexpectedEnd, "SUM(1": calc.UnbalancedParenthesis, "1~2": calc.UnexpectedCharacter,
		`"abc`: calc.UnterminatedString, "#FOO": calc.BadErrorLiteral, "1E+": calc.BadNumber,
		"Sheet1!": calc.BadReference, "{1,2;3}": calc.ArrayRagged, "{A1}": calc.BadArrayElement,
		"{{1}}": calc.NestedArray, "{1,2": calc.UnbalancedBrace, "Table1[Col": calc.UnbalancedBracket,
	} {
		var se *calc.SyntaxError
		if _, err := calc.Parse(text); !errors.As(err, &se) || se.Problem != want {
			t.Errorf("%s: %v, want %s", text, err, want)
		}
	}
}

func ExampleAsRead() {
	f, err := calc.Parse("=sum( A1 , 1.50 )")
	if err != nil {
		panic(err)
	}
	fmt.Println(f.Format(calc.AsRead()))
	fmt.Println(f.Shift(1, 0).Format(calc.AsRead()))
	// Output:
	// sum( A1 , 1.50 )
	// SUM(A2,1.5)
}
