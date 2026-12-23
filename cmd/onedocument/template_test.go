package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// What is filled from an encrypted template stays encrypted unless -decrypt
// asks otherwise.
func TestTemplateEncrypted(t *testing.T) {
	locked, err := officecrypt.EncryptBytes(docx(t, "Dear {{ name }}"), "secret", officecrypt.WithSpinCount(1000))
	if err != nil {
		t.Fatal(err)
	}
	folder(t, map[string][]byte{"locked.docx": locked, "data.json": []byte(`{"name":"Ada"}`)})
	for _, test := range []struct {
		out     string
		decrypt []string
		sealed  bool
	}{
		{"kept.docx", nil, true},
		{"open.docx", []string{"-decrypt"}, false},
	} {
		args := append([]string{"template", "-o", test.out, "-password", "secret"}, test.decrypt...)
		got := invoke(nil, append(args, "locked.docx", "data.json")...)
		if got.status != 0 || strings.Contains(got.stderr, "not encrypted") == test.sealed {
			t.Fatal(test.out, got.status, got.stderr)
		}
		data, err := os.ReadFile(test.out)
		if err != nil {
			t.Fatal(err)
		}
		if sealed := bytes.HasPrefix(data, []byte{0xD0, 0xCF}); sealed != test.sealed {
			t.Error(test.out, "encrypted:", sealed)
		}
	}
}

// recalc keeps an encrypted workbook encrypted, and writes it as text only
// when asked to in the clear.
func TestRecalcEncrypted(t *testing.T) {
	wb := spreadsheet.New()
	if err := wb.SheetAt(0).Cell("A1").SetFormula("=1+1"); err != nil {
		t.Fatal(err)
	}
	var plain bytes.Buffer
	if _, err := wb.WriteTo(&plain); err != nil {
		t.Fatal(err)
	}
	locked, err := officecrypt.EncryptBytes(plain.Bytes(), "secret", officecrypt.WithSpinCount(1000))
	if err != nil {
		t.Fatal(err)
	}
	folder(t, map[string][]byte{"locked.xlsx": locked})
	args := []string{"recalc", "locked.xlsx", "-password", "secret", "-o", "a.csv"}
	if got := invoke(nil, args...); got.status == 0 {
		t.Fatal("written in the clear unasked", got.stderr)
	}
	if got := invoke(nil, append(args, "-decrypt")...); got.status != 0 || !strings.Contains(got.stderr, "not encrypted") {
		t.Fatal(got.status, got.stderr)
	}
}
