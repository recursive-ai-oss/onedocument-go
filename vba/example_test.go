package vba_test

import (
	"bytes"
	"fmt"

	"recursiveai.org/go/onedocument/vba"
)

func Example() {
	p := vba.NewProject("Tools")
	p.AddModule("Hello", vba.Standard, "Sub Greet()\r\nEnd Sub\r\n")
	f, err := p.Compound() // what a vbaProject.bin part holds
	if err != nil {
		panic(err)
	}
	var b bytes.Buffer
	if _, err := f.WriteTo(&b); err != nil {
		panic(err)
	}

	file, err := vba.OpenBytes(b.Bytes())
	if err != nil {
		panic(err)
	}
	for _, m := range file.Project().Modules {
		fmt.Printf("%s %s\n%q\n", m.Kind, m.ExportName(), m.Source)
	}
	// Output:
	// standard Hello.bas
	// "Attribute VB_Name = \"Hello\"\r\nSub Greet()\r\nEnd Sub\r\n"
}

func ExampleCompress() {
	packed := vba.Compress([]byte("aaaaaaaaaaaaaaaaaaaaaaaa"))
	plain, err := vba.Decompress(packed, 0)
	fmt.Printf("%x %s %v\n", packed, plain, err)
	// Output: 0103b002611400 aaaaaaaaaaaaaaaaaaaaaaaa <nil>
}
