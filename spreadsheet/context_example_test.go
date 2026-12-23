package spreadsheet_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"recursiveai.org/go/onedocument/spreadsheet"
)

// Reading a large file can be abandoned through its context.
func ExampleReadFileContext() {
	type Order struct{ ID int }
	dir, err := os.MkdirTemp("", "orders")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "orders.xlsx")
	if err := spreadsheet.WriteFile(path, []Order{{7}, {8}}); err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	orders, err := spreadsheet.ReadFileContext[Order](ctx, path)
	fmt.Println(orders, err)
	cancel()
	_, err = spreadsheet.ReadFileContext[Order](ctx, path)
	fmt.Println(errors.Is(err, context.Canceled))
	// Output:
	// [{7} {8}] <nil>
	// true
}
