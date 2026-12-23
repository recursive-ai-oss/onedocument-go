package htmlsheet_test

import (
	"os"

	"recursiveai.org/go/onedocument/html"
	"recursiveai.org/go/onedocument/html/htmlsheet"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func ExampleWrite() {
	wb := spreadsheet.New()
	if err := wb.SheetAt(0).Cell("A1").SetString("<total>"); err != nil {
		panic(err)
	}
	if _, err := htmlsheet.Write(os.Stdout, wb, html.Fragment()); err != nil {
		panic(err)
	}
	// Output:
	// <section>
	// <h2>Sheet1</h2>
	// <table>
	// <tbody>
	// <tr><td>&lt;total&gt;</td></tr>
	// </tbody>
	// </table>
	// </section>
}
