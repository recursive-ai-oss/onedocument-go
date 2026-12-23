package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/officecrypt"
)

// What is converted from an encrypted file stays encrypted unless -decrypt
// asks otherwise, and only an output in the clear is warned about.
func TestConvertEncrypted(t *testing.T) {
	locked, err := officecrypt.EncryptBytes(docx(t, "Alpha"), "secret", officecrypt.WithSpinCount(1000))
	if err != nil {
		t.Fatal(err)
	}
	folder(t, map[string][]byte{"locked.docx": locked})
	for _, test := range []struct {
		args   []string
		sealed bool
		warns  bool
	}{
		{[]string{"convert", "locked.docx", "kept.docx", "-password", "secret"}, true, false},
		{[]string{"convert", "locked.docx", "open.docx", "-password", "secret", "-decrypt"}, false, true},
		{[]string{"convert", "locked.docx", "words.txt", "-password", "secret"}, false, true},
	} {
		got := invoke(nil, test.args...)
		if got.status != 0 || strings.Contains(got.stderr, "not encrypted") != test.warns {
			t.Fatal(test.args, got.status, got.stderr)
		}
		data, err := os.ReadFile(test.args[2])
		if err != nil {
			t.Fatal(err)
		}
		if sealed := bytes.HasPrefix(data, []byte{0xD0, 0xCF}); sealed != test.sealed {
			t.Error(test.args, "encrypted:", sealed)
		}
	}
}
