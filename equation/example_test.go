package equation_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/document"
)

func Example() {
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("")
	eq, err := p.AppendEquation("x=(a+b)/2")
	if err != nil {
		fmt.Println(err)
		return
	}
	for it := range eq.Items() {
		fmt.Printf("%s %q\n", it.Kind(), it.Text())
	}
	fmt.Println(eq.Linear())
	// Output:
	// r "x="
	// f ""
	// x=(a+b)/2
}
