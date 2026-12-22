package csv_test

import (
	"fmt"
	"os"
	"strings"

	"recursiveai.org/go/onedocument/csv"
)

func ExampleReader() {
	r := csv.NewReader(strings.NewReader("name;price\r\n\"Nut; large\";0,10\r\n"))
	for r.Next() {
		fmt.Printf("%q\n", r.Record())
	}
	fmt.Printf("%c %v\n", r.Delimiter(), r.Err())
	// Output:
	// ["name" "price"]
	// ["Nut; large" "0,10"]
	// ; <nil>
}

func ExampleValueParser() {
	var p csv.ValueParser
	for _, s := range []string{"$1,234.50", "50%", "2020-01-02", "007"} {
		v := p.Parse(s)
		fmt.Println(v.Kind, v.Number, v.Format)
	}
	// Output:
	// number 1234.5 $#,##0.00_);[Red]($#,##0.00)
	// percent 0.5 0%
	// date 43832 m/d/yyyy
	// text 0
}

func ExampleWriter() {
	w := csv.NewWriter(os.Stdout, csv.NoByteOrderMark(), csv.WithLineEnding("\n"))
	w.Write([]string{"a,b", "=1+1"})
	w.Number(-1.5)
	w.EndRecord()
	if err := w.Flush(); err != nil {
		fmt.Println(err)
	}
	// Output:
	// "a,b","'=1+1"
	// -1.5
}

func ExampleReadWorkbook() {
	wb, _, err := csv.ReadWorkbook(strings.NewReader("qty,when\n3,2020-01-02\n"))
	if err != nil {
		fmt.Println(err)
		return
	}
	sheet := wb.SheetAt(0)
	n, _ := sheet.Cell("A2").Number()
	d, _ := sheet.Cell("B2").Date()
	fmt.Println(n, d.Format("2 January 2006"))
	if _, err := csv.WriteSheet(os.Stdout, sheet, csv.NoByteOrderMark(), csv.WithLineEnding("\n"), csv.Unformatted()); err != nil {
		fmt.Println(err)
	}
	// Output:
	// 3 2 January 2020
	// qty,when
	// 3,43832
}

func ExampleRowsOf() {
	type item struct {
		Name string
		Qty  int
	}
	for it, err := range csv.RowsOf[item](csv.NewReader(strings.NewReader("qty,name\n2,bolt\n5,nut\n"))) {
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(it.Name, it.Qty)
	}
	// Output:
	// bolt 2
	// nut 5
}
