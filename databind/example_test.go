package databind_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/databind"
)

func ExampleXML() {
	data, err := databind.XML([]byte(`<order number="7"><item>pen</item><item>ink</item></order>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	number, _ := data.Root().Attr("", "number")
	fmt.Println(data.Root().LocalName(), number)
	// Output: order 7
}

type row map[string]string

func (r row) Field(name string) (any, bool) { v, ok := r[name]; return v, ok }

func ExampleRecord() {
	var r databind.Record = row{"name": "Ada"}
	fmt.Println(r.Field("name"))
	// Output: Ada true
}
