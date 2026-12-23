package document_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/document"
)

func ExampleDocument_ReplaceText() {
	doc := document.New()
	body, _ := doc.Body()
	p, _ := body.AddParagraph("Acme Ltd agrees with ACME LTD.")
	report, err := doc.ReplaceText("Acme Ltd", "Example Ltd")
	fmt.Println(len(report.Items), err)
	fmt.Println(p.Text())
	// Output:
	// 2 <nil>
	// Example Ltd agrees with Example Ltd.
}
