package document_test

import (
	"bytes"
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/document"
)

func TestMailMergeSettings(t *testing.T) {
	d := document.New()
	want := document.MailMergeSettings{Type: "email", DataType: "spreadsheet", ConnectString: "c", Query: "q",
		DataSource: "file:///data.xlsx", HeaderSource: "file:///head.csv", KeepBlankLines: true, Destination: "email",
		AddressField: "Mail", Subject: "Hello", AsAttachment: true, ViewMergedData: true, ActiveRecord: 3}
	if err := d.SetMailMergeSettings(want); err != nil {
		t.Fatal(err)
	}
	reopen := func() {
		var b bytes.Buffer
		if _, err := d.WriteTo(&b); err != nil {
			t.Fatal(err)
		}
		var err error
		if d, err = document.OpenBytes(b.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	reopen()
	if got, ok := d.MailMergeSettings(); !ok || got != want {
		t.Errorf("%+v", got)
	}
	want.HeaderSource, want.DataSource, want.ActiveRecord = "", "file:///other.xlsx", 0
	if err := d.SetMailMergeSettings(want); err != nil {
		t.Fatal(err)
	}
	reopen()
	if got, _ := d.MailMergeSettings(); got != want {
		t.Errorf("%+v", got)
	}
	if err := d.SetMailMergeSettings(document.MailMergeSettings{Type: "letters"}); err == nil {
		t.Error("an unknown type was taken")
	}
	if err := d.RemoveMailMergeSettings(); err != nil {
		t.Fatal(err)
	}
	reopen()
	if _, ok := d.MailMergeSettings(); ok {
		t.Error("the settings are still there")
	}
}

func ExampleDocument_SetMailMergeSettings() {
	d := document.New()
	err := d.SetMailMergeSettings(document.MailMergeSettings{Type: "catalog", DataSource: "file:///people.csv"})
	s, ok := d.MailMergeSettings()
	fmt.Println(s.Type, s.DataType, s.DataSource, ok, err)
	// Output: catalog textFile file:///people.csv true <nil>
}
