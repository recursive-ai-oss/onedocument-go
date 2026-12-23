package onedocument_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/officecrypt"
)

// A document opened with its password is encrypted with it again when saved.
func ExampleWithPassword() {
	var plain, sealed bytes.Buffer
	if _, err := document.New().WriteTo(&plain); err != nil {
		fmt.Println(err)
		return
	}
	if err := officecrypt.NewProtection("secret").Seal(context.Background(), &sealed, plain.Bytes()); err != nil {
		fmt.Println(err)
		return
	}

	_, err := document.OpenBytes(sealed.Bytes())
	fmt.Println("without a password:", errors.Is(err, diag.ErrPassword))

	d, err := document.OpenBytes(sealed.Bytes(), document.WithPassword("secret"))
	if err != nil {
		fmt.Println(err)
		return
	}
	var saved, open bytes.Buffer
	if _, err := d.WriteTo(&saved); err != nil {
		fmt.Println(err)
		return
	}
	if _, err := d.WriteToContext(context.Background(), &open, officecrypt.WithoutEncryption()); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("saved encrypted:", !bytes.HasPrefix(saved.Bytes(), []byte("PK")))
	fmt.Println("asked for in the clear:", bytes.HasPrefix(open.Bytes(), []byte("PK")))
	// Output:
	// without a password: true
	// saved encrypted: true
	// asked for in the clear: true
}
