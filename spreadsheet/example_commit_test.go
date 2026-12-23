package spreadsheet_test

import (
	"fmt"
	"log"

	"recursiveai.org/go/onedocument/spreadsheet"
)

func ExampleWorkbook_Commit() {
	w := spreadsheet.New()
	if err := w.Commit(); err != nil {
		log.Fatal(err)
	}
	fmt.Println("committed")
	// Output: committed
}
