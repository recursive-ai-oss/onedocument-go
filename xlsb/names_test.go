package xlsb_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/xlsb"
)

func ExampleRecord_Name() {
	fmt.Println(xlsb.Record{Type: 0}.Name(), xlsb.Record{Type: 156}.Name())
	// Output: BrtRowHdr BrtBundleSh
}
