package inspect_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/inspect"
)

func ExampleInspect() {
	found, err := inspect.Inspect(commented("ask Ann before sending"))
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, f := range found.Findings {
		fmt.Println(f.Category, f.Part, f.Count)
	}
	// Output:
	// comments /word/comments.xml 1
}

func ExampleSanitize() {
	_, report, err := inspect.Sanitize(commented("ask Ann before sending"), inspect.Only(inspect.Comments))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(report.Statuses[inspect.Comments], report.Verified)
	// Output:
	// removed true
}
