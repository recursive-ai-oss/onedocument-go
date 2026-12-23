package textops_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/textops"
)

func ExampleQuery_Compile() {
	m, err := textops.Query{Find: `(\d+) EUR`, Regexp: true}.Compile()
	if err != nil {
		fmt.Println(err)
		return
	}
	text := "total: 12 EUR"
	for _, match := range m.Find(text) {
		fmt.Println(text[match.Start:match.End], "->", m.Replacement(text, match, "EUR $1"))
	}
	// Output: 12 EUR -> EUR 12
}
