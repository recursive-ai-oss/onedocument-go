package spreadsheet_test

import (
	"fmt"
	"os"
	"path/filepath"

	"recursiveai.org/go/onedocument/spreadsheet"
)

// The "col" tag names the column of a field and may give its number format.
func ExampleReadFile() {
	type Order struct {
		ID    int     `col:"Order ID"`
		Total float64 `col:",format=#,##0.00"`
		Note  string  `col:"-"`
	}
	dir, err := os.MkdirTemp("", "orders")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "orders.xlsx")
	if err := spreadsheet.WriteFile(path, []Order{{ID: 7, Total: 1200.5}, {ID: 8, Total: 42}}); err != nil {
		panic(err)
	}
	orders, err := spreadsheet.ReadFile[Order](path)
	if err != nil {
		panic(err)
	}
	for _, o := range orders {
		fmt.Println(o.ID, o.Total)
	}
	// Output:
	// 7 1200.5
	// 8 42
}
