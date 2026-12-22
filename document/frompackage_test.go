package document_test

import (
	"fmt"
	"log"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
)

func ExampleFromPackage() {
	pkg := document.New().Package()
	d, err := document.FromPackage(pkg, document.WithDefects([]diag.Defect{{Code: "mine.repaired"}}))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(d.Format(), len(d.Defects()), d.Defects()[0].Code)
	// Output: docx 1 mine.repaired
}
