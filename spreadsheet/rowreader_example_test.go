package spreadsheet_test

import (
	"bytes"
	"fmt"
	"log"

	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xlsb"
)

// A RowReader is how rows arrive from a stream, whatever the format of the
// file, so one function serves them all.
func ExampleRowReader() {
	sum := func(rows spreadsheet.RowReader) (total float64) {
		defer rows.Close()
		for row, err := range rows.Rows() {
			if err != nil {
				log.Fatal(err)
			}
			for _, c := range row.Cells {
				total += c.Number
			}
		}
		return total
	}

	wb := spreadsheet.New()
	sheet := wb.Sheet("Sheet1")
	sheet.Cell("A1").SetNumber(1200)
	sheet.Cell("A2").SetNumber(34)

	// The sheet of a workbook in memory, or one that was opened.
	rows, err := sheet.Stream()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(sum(rows))

	// A binary workbook, read without loading it.
	var file bytes.Buffer
	if _, err := xlsb.Write(&file, wb); err != nil {
		log.Fatal(err)
	}
	binary, err := xlsb.OpenStreamBytes(file.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	defer binary.Close()
	same, err := binary.Rows(0)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(sum(same))
	// Output:
	// 1234
	// 1234
}
