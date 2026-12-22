package numfmt_test

import (
	"errors"
	"fmt"

	"recursiveai.org/go/onedocument/numfmt"
)

func Example() {
	f, err := numfmt.Parse(`#,##0.00;[Red](#,##0.00)`)
	if err != nil {
		fmt.Println(err)
		return
	}
	text, res := f.FormatNumber(-1234.5, numfmt.Options{})
	fmt.Println(text, res.Color)
	// Output: (1,234.50) Red
}

func ExampleParse() {
	_, err := numfmt.Parse("0.00@")
	fmt.Println(errors.Is(err, numfmt.ErrSyntax))
	// Output: true
}

func ExampleFormat_AppendNumber() {
	date := numfmt.MustParse("d mmmm yyyy")
	de, _ := numfmt.LocaleByName("de-DE")
	buf, _ := date.AppendNumber(nil, 45000, numfmt.Options{Locale: de})
	fmt.Printf("%s\n", buf)
	// Output: 15 März 2023
}

func ExampleFormat_FormatText() {
	f := numfmt.MustParse(`0;-0;0;"Note: "@`)
	text, _ := f.FormatText("late", numfmt.Options{})
	fmt.Println(text)
	// Output: Note: late
}

func ExampleDateSystem() {
	day, _ := numfmt.Date1900.Serial(1900, 3, 1)
	year, month, dom, _ := numfmt.Date1904.Date(day)
	fmt.Println(day, year, month, dom)
	// Output: 61 1904 March 2
}

func ExampleBuiltInCode() {
	code, _ := numfmt.BuiltInCode(14, nil)
	fmt.Println(code)
	// Output: m/d/yyyy
}

func ExampleParseText() {
	f, _ := numfmt.ParseText("abc")
	text, _ := f.FormatNumber(0, numfmt.Options{})
	fmt.Println(text)
	// Output: a43c
}
