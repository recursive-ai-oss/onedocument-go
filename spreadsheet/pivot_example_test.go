package spreadsheet_test

import (
	"fmt"
	"strings"

	"recursiveai.org/go/onedocument/spreadsheet"
)

// salesBook returns a workbook with a small block of sales on sheet Data and
// an empty sheet Summary.
func salesBook() (*spreadsheet.Workbook, *spreadsheet.Sheet) {
	wb := spreadsheet.New()
	data := wb.SheetAt(0)
	if data == nil {
		data, _ = wb.AddSheet("Data")
	}
	data.SetName("Data")
	for r, row := range [][]any{
		{"Region", "Product", "Sales"},
		{"East", "A", 100.0}, {"East", "B", 200.0}, {"West", "A", 300.0}, {"West", "B", 50.0},
	} {
		for c, v := range row {
			switch v := v.(type) {
			case string:
				data.CellAt(r+1, c+1).SetString(v)
			case float64:
				data.CellAt(r+1, c+1).SetNumber(v)
			}
		}
	}
	summary, _ := wb.AddSheet("Summary")
	return wb, summary
}

func printCells(s *spreadsheet.Sheet, block string) {
	g, _ := spreadsheet.ParseRange(block)
	for row := g.From.Row; row <= g.To.Row; row++ {
		var line []string
		for col := g.From.Column; col <= g.To.Column; col++ {
			line = append(line, s.CellAt(row, col).DisplayText())
		}
		fmt.Println(strings.TrimRight(strings.Join(line, " | "), " "))
	}
}

func addSales(s *spreadsheet.Sheet) (*spreadsheet.PivotTable, error) {
	return s.AddPivotTable(spreadsheet.Ref{Row: 1, Column: 1}, spreadsheet.PivotOptions{
		Source: spreadsheet.PivotSource{Sheet: "Data", Range: "A1:C5"},
		PivotLayout: spreadsheet.PivotLayout{
			Rows: []spreadsheet.PivotField{{Name: "Region"}},
			Data: []spreadsheet.PivotData{{Field: "Sales"}},
		},
	})
}

func ExampleSheet_AddPivotTable() {
	_, summary := salesBook()
	table, err := addSales(summary)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(table.Name(), table.Location())
	printCells(summary, "A1:B4")
	// Output:
	// PivotTable1 A1:B4
	// Row Labels | Sum of Sales
	// East | 300
	// West | 350
	// Grand Total | 650
}

func ExamplePivotTable_SetLayout() {
	_, summary := salesBook()
	table, _ := addSales(summary)
	layout := table.Layout()
	layout.Columns = []spreadsheet.PivotField{{Name: "Product"}}
	layout.Rows[0].Sort = spreadsheet.PivotDescending
	if err := table.SetLayout(layout); err != nil {
		fmt.Println(err)
		return
	}
	printCells(summary, "A1:D5")
	// Output:
	// Sum of Sales | Column Labels |  |
	// Row Labels | A | B | Grand Total
	// West | 300 | 50 | 350
	// East | 100 | 200 | 300
	// Grand Total | 400 | 250 | 650
}

func ExampleWorkbook_RefreshPivotTables() {
	wb, summary := salesBook()
	addSales(summary)
	wb.Sheet("Data").Cell("C2").SetNumber(1100)

	done, err := wb.RefreshPivotTables()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(done[0].Table.Name(), done[0].Status)
	v, _ := summary.Cell("D1").Evaluate(`GETPIVOTDATA("Sales",A1,"Region","East")`)
	fmt.Println(v)
	// Output:
	// PivotTable1 refreshed
	// 1300
}
