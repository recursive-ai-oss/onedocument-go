package pptbin_test

import (
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/pptbin"
)

func ExampleFile_PersistObject() {
	f, err := pptbin.OpenFile("../officecrypt/testdata/plain.ppt")
	if err != nil {
		fmt.Println(err)
		return
	}
	r, err := f.PersistObject(f.UserEdits()[0].DocumentPersistID)
	fmt.Println(pptbin.RecordName(r.Type), err)
	// Output: RT_Document <nil>
}

func TestRecords(t *testing.T) {
	f, err := pptbin.OpenFile("../officecrypt/testdata/plain.ppt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.PersistObject(1 << 19); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
	if _, err := f.RecordAt(1 << 30); !errors.Is(err, diag.ErrFormat) {
		t.Error(err)
	}
	if got := pptbin.RecordName(0xF004); got != "OfficeArtSpContainer" {
		t.Error(got)
	}
}
