package calc_test

import (
	"context"
	"fmt"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/numfmt"
)

func ExampleWithLocale() {
	de, _ := numfmt.LocaleByName("de-DE")
	f, _ := calc.Parse(`=("2,5"*3)&" EUR"`)
	v, _ := calc.NewEvaluator(nil, calc.WithLocale(de)).Eval(context.Background(), f, calc.Cell{})
	text, _ := calc.ToText(v)
	fmt.Println(text)
	// Output: 7,5 EUR
}
