package docbin_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/docbin"
)

func ExampleSprmName() {
	fmt.Println(docbin.SprmName(0x0835), docbin.SprmName(0x2416))
	// Output: sprmCFBold sprmPFInTable
}
