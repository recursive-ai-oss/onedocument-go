package onedocument_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/diag"
)

// A decrypted OpenDocument file is saved encrypted again.
func TestEncryptedODTStaysEncrypted(t *testing.T) {
	src, err := os.ReadFile("officecrypt/testdata/argon2.odt")
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "a.odt")
	if err := os.WriteFile(name, src, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := onedocument.Open(name); !errors.Is(err, diag.ErrPassword) {
		t.Fatalf("without a password: %v", err)
	}
	f, err := onedocument.Open(name, onedocument.WithPassword("test-password"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := onedocument.Open(name); !errors.Is(err, diag.ErrPassword) {
		t.Fatalf("saved in the clear: %v", err)
	}
}
