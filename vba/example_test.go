package vba_test

import (
	"bytes"
	"crypto/sha256"
	"fmt"

	"recursiveai.org/go/onedocument/ole"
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

// workbookWithMacros is a bare binary workbook with a project of one module.
func workbookWithMacros() []byte {
	f := ole.New()
	// The globals of a workbook: a BOF record, a code page and an EOF record.
	if err := f.SetStream("Workbook", []byte{9, 8, 4, 0, 0, 6, 5, 0, 0x42, 0, 2, 0, 0xB0, 4, 0x0A, 0, 0, 0}); err != nil {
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
	p := vba.NewProject("Tools")
	p.AddModule("Hello", vba.Standard, "Sub Greet()\r\nEnd Sub\r\n")
	if _, err := file.SetProject(p); err != nil {
		panic(err)
	}
	var out bytes.Buffer
	if _, err := file.WriteTo(&out); err != nil {
		panic(err)
	}
	return out.Bytes()
}

func ExampleFindStoredProject() {
	f, err := ole.OpenBytes(workbookWithMacros())
	if err != nil {
		panic(err)
	}
	p, err := vba.FindStoredProject(f)
	if err != nil {
		panic(err)
	}
	fmt.Println(p.Root, len(p.Signatures))
	// Output: /_VBA_PROJECT_CUR 0
}

func ExampleStoreSignatures() {
	f, err := ole.OpenBytes(workbookWithMacros())
	if err != nil {
		panic(err)
	}
	// Package sign makes real ones; this one is only kept.
	err = vba.StoreSignatures(f, []vba.StoredSignature{{Kind: vba.LegacySignature, Data: []byte("made elsewhere")}})
	if err != nil {
		panic(err)
	}
	p, err := vba.FindStoredProject(f)
	if err != nil {
		panic(err)
	}
	fmt.Printf("%v %.14s\n", p.Signatures[0].Kind, p.Signatures[0].Data)
	// Output: legacy made elsewhere
}

func ExampleWriteSignedContent() {
	f, err := ole.OpenBytes(workbookWithMacros())
	if err != nil {
		panic(err)
	}
	h := sha256.New()
	if err := vba.WriteSignedContent(h, f, "/_VBA_PROJECT_CUR", vba.V3Signature); err != nil {
		panic(err)
	}
	fmt.Println(len(h.Sum(nil)))
	// Output: 32
}
