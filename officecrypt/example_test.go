package officecrypt_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/officecrypt"
)

func Example() {
	// Any Office Open XML package; these bytes stand in for one.
	pkg := []byte("PK\x03\x04 the zip package")

	file, err := officecrypt.EncryptBytes(pkg, "test-password")
	if err != nil {
		fmt.Println(err)
		return
	}
	info, _ := officecrypt.Inspect(bytes.NewReader(file), int64(len(file)))
	fmt.Println(info.Scheme, info.Cipher, info.KeyBits)

	_, err = officecrypt.DecryptBytes(file, "guess")
	fmt.Println(errors.Is(err, diag.ErrPassword))

	// The package is decrypted as it is read.
	p, err := officecrypt.Open(bytes.NewReader(file), int64(len(file)), "test-password")
	if err != nil {
		fmt.Println(err)
		return
	}
	plain, _ := p.Bytes()
	fmt.Println(bytes.Equal(plain, pkg))
	// Output:
	// agile AES 256
	// true
	// true
}

func ExamplePasswordHash() {
	// The values of the attributes algorithmName, saltValue, spinCount and
	// hashValue of a sheetProtection element.
	stored, err := officecrypt.NewPasswordHash("test-password")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(stored.Algorithm, stored.SpinCount)
	fmt.Println(stored.Verify("test-password"))
	fmt.Println(errors.Is(stored.Verify("other"), diag.ErrPassword))
	// Output:
	// SHA-512 100000
	// <nil>
	// true
}

func ExampleDecryptBinary() {
	file, err := os.ReadFile("testdata/rc4.xls")
	if err != nil {
		fmt.Println(err)
		return
	}
	_, err = officecrypt.DecryptBinary(bytes.NewReader(file), int64(len(file)), "")
	fmt.Println(errors.Is(err, diag.ErrPassword))
	// Output: true
}

func ExampleEncryptXLS() {
	file, err := os.ReadFile("testdata/plain.xls")
	if err != nil {
		fmt.Println(err)
		return
	}
	var out bytes.Buffer
	if err := officecrypt.EncryptXLS(&out, bytes.NewReader(file), int64(len(file)), "secret"); err != nil {
		fmt.Println(err)
		return
	}
	b, err := officecrypt.DecryptBinary(bytes.NewReader(out.Bytes()), int64(out.Len()), "secret")
	fmt.Println(b.Info.Scheme == officecrypt.CryptoAPI, err)
	// Output: true <nil>
}
