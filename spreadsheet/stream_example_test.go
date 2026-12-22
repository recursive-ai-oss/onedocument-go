package spreadsheet_test

import (
	"bytes"
	"fmt"
	"log"

	"recursiveai.org/go/onedocument/spreadsheet"
)

func ExampleStreamWriter() {
	var file bytes.Buffer
	sw := spreadsheet.NewStreamWriter(&file)
	money, err := sw.Style(spreadsheet.Style{NumberFormat: "#,##0.00"})
	if err != nil {
		log.Fatal(err)
	}
	sh, err := sw.NewSheet("Sales", spreadsheet.SheetOptions{FreezeRows: 1})
	if err != nil {
		log.Fatal(err)
	}
	if err := sh.WriteRow("Region", "Total"); err != nil {
		log.Fatal(err)
	}
	if err := sh.WriteRow("North", spreadsheet.OutCell{
		Value: spreadsheet.Value{Type: spreadsheet.Number, Number: 1200}, Style: money}); err != nil {
		log.Fatal(err)
	}
	if err := sw.Close(); err != nil {
		log.Fatal(err)
	}

	wb, err := spreadsheet.OpenBytes(file.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	rs, err := wb.Sheet("Sales").Stream()
	if err != nil {
		log.Fatal(err)
	}
	defer rs.Close()
	for row, err := range rs.Rows() {
		if err != nil {
			log.Fatal(err)
		}
		for i := range row.Cells {
			c := &row.Cells[i]
			fmt.Println(c.Ref(), c.Text(), c.Number)
		}
	}
	// Output:
	// A1 Region 0
	// B1 Total 0
	// A2 North 0
	// B2  1200
}

func ExampleRowsOf() {
	type Order struct {
		ID       int
		Customer string  `col:"Client"`
		Total    float64 `col:",format=#,##0.00"`
	}
	var file bytes.Buffer
	if err := spreadsheet.Write(&file, []Order{{1, "Ann", 10.5}, {2, "Bo", 2}}); err != nil {
		log.Fatal(err)
	}
	wb, err := spreadsheet.OpenBytes(file.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	for o, err := range spreadsheet.RowsOf[Order](wb) {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(o.ID, o.Customer, o.Total)
	}
	// Output:
	// 1 Ann 10.5
	// 2 Bo 2
}
