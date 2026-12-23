package officecrypt

import "recursiveai.org/go/onedocument/internal/binarycrypt"

// What the tests outside the package reach of its insides.
type (
	Cipher        = rc4Cipher
	RecordCipher  = recordCipher
	SummaryStream = binarycrypt.SummaryStream
)

const (
	WordDocumentStream = wordDocumentStream
	TableStream        = tableStream
	DataStream         = dataStream
)

var (
	NewCipher               = newCipher
	NewDOC                  = newDOC
	NewFilePass             = newFilePass
	ParseFilePass           = parseFilePass
	OpenDOC                 = openDOC
	OpenHeader              = openHeader
	WithEncryptedProperties = withEncryptedProperties
)
