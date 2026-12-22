package officecrypt_test

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"errors"
	"fmt"
	"log"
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

	_, err = officecrypt.Decrypt(file, "guess")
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

func ExampleNewFilePass() {
	// The writer of a binary workbook puts the FILEPASS record after the
	// first BOF and passes every record that follows through the cipher.
	filePass, cipher, err := officecrypt.NewFilePass("test-password")
	if err != nil {
		fmt.Println(err)
		return
	}
	const label, offset = 0x0204, 200
	data := []byte("cell contents")
	cipher.EncryptRecord(label, offset, data)

	// A reader makes its cipher from the record it finds.
	read, err := officecrypt.ParseFilePass(filePass, "test-password")
	if err != nil {
		fmt.Println(err)
		return
	}
	read.DecryptRecord(label, offset, data)
	fmt.Printf("%v: %s\n", read.Info().Scheme, data)
	// Output: rc4-cryptoapi: cell contents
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

func ExampleNewDOC() {
	// The header starts the Table stream; lKey and the flags go in the file
	// information block.
	lKey, table, _, err := officecrypt.NewDOC("test-password")
	if err != nil {
		fmt.Println(err)
		return
	}
	c, err := officecrypt.OpenDOC(lKey, false, table, "test-password")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(c.Info().Scheme, c.Info().KeyBits)
	// Output: rc4-cryptoapi 128
}

func ExampleOpenHeader() {
	// The data of a CryptSession10Container, then a persist object of a
	// presentation, whose identifier selects its key.
	writer, header, err := officecrypt.NewCipher("test-password")
	if err != nil {
		fmt.Println(err)
		return
	}
	object := []byte("a persist object")
	writer.CryptPersist(3, object)

	reader, err := officecrypt.OpenHeader(header, "test-password")
	if err != nil {
		fmt.Println(err)
		return
	}
	reader.CryptPersist(3, object)
	fmt.Printf("%s\n", object)
	// Output: a persist object
}

func ExampleODFEntry_Decrypt() {
	// The values come from the manifest entry and the data from the zip
	// entry; here they are made on the spot.
	entry := officecrypt.ODFEntry{Cipher: officecrypt.ODFAES256GCM, Salt: []byte("0123456789abcdef"), Iterations: 1000}
	start := sha1.Sum([]byte("test-password"))
	key, _ := pbkdf2.Key(sha1.New, string(start[:]), entry.Salt, entry.Iterations, 32)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, gcm.NonceSize())
	data := gcm.Seal(nonce, nonce, []byte("deflated content"), nil)

	plain, err := entry.Decrypt("test-password", data)
	fmt.Println(string(plain), err)
	// Output: deflated content <nil>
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

func ExampleEncryptODF() {
	entry, stored, err := officecrypt.EncryptODF("secret", []byte("compressed data"))
	if err != nil {
		log.Fatal(err)
	}
	plain, err := entry.Decrypt("secret", stored)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s\n", plain)
	// Output: compressed data
}
