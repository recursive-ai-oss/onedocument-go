package document_test

import (
	"fmt"
	"log"

	"recursiveai.org/go/onedocument/document"
)

func ExampleDocument_Commit() {
	d := document.New()
	if err := d.Commit(); err != nil {
		log.Fatal(err)
	}
	fmt.Println("committed")
	// Output: committed
}
