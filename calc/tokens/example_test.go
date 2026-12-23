package tokens_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
)

func ExampleDecode() {
	// PtgInt 2, PtgInt 3, PtgAdd.
	n, err := tokens.Decode([]byte{0x1E, 2, 0, 0x1E, 3, 0, 0x03}, nil, tokens.Context{Names: noNames{}})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println((&calc.Formula{Root: n}).String())
	// Output: 2+3
}

// noNames is a workbook without sheets, names or tables.
type noNames struct{}

func (noNames) TokenSheet(int) (calc.SheetSpec, bool) { return calc.SheetSpec{}, false }

func (noNames) TokenName(int) (calc.SheetSpec, string, bool) { return calc.SheetSpec{}, "", false }

func (noNames) TokenExternName(int, int) (calc.SheetSpec, string, bool) {
	return calc.SheetSpec{}, "", false
}

func (noNames) TokenTable(int) (string, []string, bool) { return "", nil, false }

func ExampleErrorByte() {
	b, ok := tokens.ErrorByte(calc.ErrorDiv0)
	fmt.Printf("%#02x %v\n", b, ok)
	// Output: 0x07 true
}
