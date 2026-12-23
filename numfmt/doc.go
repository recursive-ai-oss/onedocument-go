// Package numfmt implements Excel's number-format language: given a value and
// a format code such as "#,##0.00" or "d mmmm yyyy", it produces the text
// Excel shows, with the colour and layout hints a renderer needs. It also
// converts between serial numbers and calendar dates.
//
// Formatting a value:
//
//	f, err := numfmt.Parse(`#,##0.00`)
//	if err != nil {
//		return err
//	}
//	text, _ := f.FormatNumber(1234.5, numfmt.Options{})
//	fmt.Println(text)
//
// Parse a code once with [Parse] and use the [Format] as often as needed; it
// is safe for concurrent use. Formatting reads nothing from the host: the
// date system, the locale and the width of General come from [Options].
//
// A code has up to four sections separated by semicolons: positive numbers,
// negative numbers, zero and text, unless conditions such as [>=100] say
// otherwise (ECMA-376 Part 1, 18.8.30 and 18.8.31). Where Excel differs from
// the specification the package follows Excel.
package numfmt
