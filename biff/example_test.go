package biff_test

import (
	"bytes"
	"fmt"

	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/diag"
)

// A BIFF2 file: a beginning, one number in A1 and an end.
var file = []byte{
	0x09, 0x00, 0x04, 0x00, 0x02, 0x00, 0x10, 0x00,
	0x02, 0x00, 0x09, 0x00, 0, 0, 0, 0, 0, 0, 0, 42, 0,
	0x0A, 0x00, 0x00, 0x00,
}

func ExampleReadBytes() {
	w, lost, err := biff.ReadBytes(file)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(w.SheetAt(0).Name(), w.SheetAt(0).Cell("A1").DisplayText(), lost.Lossless())
	// Output: Sheet1 42 true
}

func ExampleNewReader() {
	r := biff.NewReader(bytes.NewReader(file), diag.Limits{})
	for {
		rec, err := r.Next()
		if err != nil {
			break
		}
		fmt.Println(rec.Type, len(rec.Data))
	}
	// Output:
	// 9 4
	// 2 9
	// 10 0
}
