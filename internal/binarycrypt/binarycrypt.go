// Package binarycrypt gives the other packages of this module the parts of
// Office encryption that are no public API: the record ciphers of binary
// workbooks and the settings of OpenDocument encryption. Package officecrypt
// holds the code and sets the functions here.
package binarycrypt

import (
	"io"

	"recursiveai.org/go/onedocument/diag"
)

// RecordCipher encrypts and decrypts the records of a binary workbook, in
// place. record is the record type, offset the position in the stream of the
// record's header, and data what follows the four header bytes. Records and
// fields that the format leaves in the clear are left alone, so a caller
// passes every record. It applies to the Workbook stream and to the pivot
// cache and revision streams, each with offsets of its own.
type RecordCipher interface {
	DecryptRecord(record uint16, offset int64, data []byte)
	EncryptRecord(record uint16, offset int64, data []byte)
}

// PropertiesCipher is a [RecordCipher] of a scheme that may also encrypt the
// document properties into a stream of their own ([MS-OFFCRYPTO] 2.3.5.4).
type PropertiesCipher interface {
	RecordCipher
	// PropertiesEncrypted reports that the file says it does.
	PropertiesEncrypted() bool
	// DecryptSummary returns the streams that the stream holds.
	DecryptSummary(stream []byte) ([]SummaryStream, error)
}

// SummaryStream is a stream or storage of the document properties held in
// the encrypted summary stream.
type SummaryStream struct {
	// Name is the name it has in the compound file.
	Name string
	// Storage says that Data is a serialised storage.
	Storage bool
	Data    []byte
}

// Set by package officecrypt. An opts argument is an []officecrypt.Option or
// nil.
var (
	// ParseFilePass checks a password against the data of a FILEPASS record
	// ([MS-XLS] 2.4.117) and returns the cipher of the records after it.
	ParseFilePass func(record []byte, password string) (RecordCipher, error)
	// NewFilePass makes the data of a FILEPASS record and its cipher.
	NewFilePass func(password string, opts any) ([]byte, RecordCipher, error)
	// ODFSettings reads what the options say about OpenDocument encryption:
	// the limits, the source of randomness, the spin count (0 if not set) and
	// the officecrypt.ODFCipher (0 if not set).
	ODFSettings func(opts any) (limits diag.Limits, random io.Reader, spin int, cipher uint8)
)
