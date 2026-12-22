package redact_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/redact"
)

func ExampleRedact() {
	in := document(`<w:p><w:r><w:t>Meet Quill</w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:t>feather today</w:t></w:r></w:p>`)
	_, report, err := redact.Redact(in, redact.Plan{Matches: []redact.Match{{Literal: "Quillfeather"}}})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(report.Replacements, report.Verified)
	// Output:
	// 1 true
}
