// Package unseal is what opening and saving protected files have in common.
package unseal

import (
	"bytes"
	"io"
	"os"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/officecrypt"
)

// Input is a package to read: the input as it was, or what it held encrypted.
type Input struct {
	R    io.ReaderAt
	Size int64
	// Protection is nil unless the input was encrypted.
	Protection *officecrypt.Protection
	Defects    []diag.Defect
}

var compound = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// Open decrypts an encrypted Office Open XML file into memory and passes
// anything else on unchanged, for its reader to judge. An encrypted file
// without a password is an error matching diag.ErrPassword.
func Open(r io.ReaderAt, size int64, password string, lim diag.Limits) (Input, error) {
	plain := Input{R: r, Size: size}
	var head [8]byte
	if n, _ := r.ReadAt(head[:], 0); n < len(head) || !bytes.Equal(head[:], compound) {
		return plain, nil
	}
	info, err := format.Detect(r, size, lim)
	if err != nil || !info.Encrypted {
		return plain, nil
	}
	if password == "" {
		return plain, diag.NewError(diag.ErrPassword, "encryption.password-required", diag.Location{},
			"the file is encrypted and no password was given")
	}
	pkg, err := officecrypt.Open(r, size, password, officecrypt.WithLimits(lim))
	if err != nil {
		return plain, err
	}
	data, err := pkg.Bytes()
	if err != nil {
		return plain, err
	}
	return Input{bytes.NewReader(data), int64(len(data)), officecrypt.NewProtection(password), pkg.Defects()}, nil
}

// File is [Open] of the file at path, which is read and closed here. It reports
// false for a file that is not encrypted or cannot be looked at, which is then
// the reader's to open.
func File(path, password string, lim diag.Limits) (Input, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return Input{}, false, nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return Input{}, false, nil
	}
	in, err := Open(f, st.Size(), password, lim)
	if err != nil {
		return Input{}, false, err
	}
	return in, in.Protection != nil, nil
}

// Refuse is the error of writing a protected model in a format that is not
// encrypted: nil when p is nil.
func Refuse(p *officecrypt.Protection, to string) error {
	if p == nil {
		return nil
	}
	return diag.NewError(diag.ErrUnsupported, "encryption.unsupported-format", diag.Location{},
		to+" cannot be encrypted; remove the encryption to write it")
}
