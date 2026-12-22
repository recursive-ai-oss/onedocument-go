package mailmerge_test

import (
	"fmt"
	"strings"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/mailmerge"
)

func letter() *document.Document {
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("Dear ")
	p.AddSimpleField(`MERGEFIELD Name`, "«Name»")
	return d
}

func ExampleMerge() {
	people := []map[string]any{{"Name": "Ada"}, {"Name": "Alan"}}
	result, err := mailmerge.Merge(letter(), people)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, file := range result.Documents {
		merged, _ := document.OpenBytes(file)
		body, _ := merged.Body()
		fmt.Println(strings.TrimSpace(body.Text()))
	}
	// Output:
	// Dear Ada
	// Dear Alan
}

func ExampleMergeFunc() {
	data, _ := mailmerge.XML([]byte(`<people><person><Name>Ada</Name></person><person><Name>Alan</Name></person></people>`))
	n := 0
	_, err := mailmerge.MergeFunc(letter(), data, func([]byte) error {
		n++
		return nil
	}, mailmerge.WithMode(mailmerge.SingleDocument))
	fmt.Println(n, err)
	// Output: 1 <nil>
}

func ExampleWithFilter() {
	people := []map[string]any{{"Name": "Ada"}, {"Name": "Alan"}, {"Name": "Grace"}}
	result, err := mailmerge.Merge(letter(), people, mailmerge.WithRange(2, 0),
		mailmerge.WithFilter(func(_ int, field func(string) (string, bool)) bool {
			name, _ := field("Name")
			return name != "Grace"
		}))
	fmt.Println(len(result.Documents), err)
	// Output: 1 <nil>
}
