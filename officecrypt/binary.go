package officecrypt

import (
	"math/bits"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/internal/binarycrypt"
)

// The records of a workbook stream that the rules below single out ([MS-XLS]
// 2.2.10).
const (
	recBOF          = 0x0809
	recEOF          = 0x000A
	recFilePass     = 0x002F
	recInterfaceHdr = 0x00E1
	recBoundSheet8  = 0x0085
	recRRDHead      = 0x0138
	recUsrExcl      = 0x0194
	recFileLock     = 0x0195
	recRRDInfo      = 0x0196

	xlsBlock = 1024 // bytes of stream per RC4 key in a workbook
	docBlock = 512  // and in a text document
	fibClear = 68   // bytes at the start of WordDocument that stay clear
	maxLKey  = 4096
)

// clearBytes is how many leading bytes of a record's data are stored as they
// are; all of them for the records that are never encrypted.
func clearBytes(record uint16, n int) int {
	switch record {
	case recBOF, 0x0009, 0x0209, 0x0409, recFilePass, recUsrExcl, recFileLock, recInterfaceHdr, recRRDInfo, recRRDHead:
		return n
	case recBoundSheet8:
		return min(4, n) // lbPlyPos, the position of the sheet
	}
	return 0
}

// recordCipher is a [binarycrypt.RecordCipher] that says what it is.
type recordCipher interface {
	binarycrypt.RecordCipher
	Info() Info
}

// DecryptRecord implements [binarycrypt.RecordCipher].
func (c *rc4Cipher) DecryptRecord(record uint16, offset int64, data []byte) {
	if n := clearBytes(record, len(data)); n < len(data) {
		c.cryptAt(data[n:], offset+4+int64(n), xlsBlock)
	}
}

// EncryptRecord implements [binarycrypt.RecordCipher].
func (c *rc4Cipher) EncryptRecord(record uint16, offset int64, data []byte) {
	c.DecryptRecord(record, offset, data)
}

// The array position of a byte under method 1 is its offset in the stream
// plus the length of its record. [MS-OFFCRYPTO] does not say; LibreOffice
// reads and writes it this way.
func (x *xorCipher) record(record uint16, offset int64, data []byte, decrypt bool) {
	for i := clearBytes(record, len(data)); i < len(data); i++ {
		k := x.array[(offset+4+int64(i)+int64(len(data)))&15]
		if decrypt {
			data[i] = bits.RotateLeft8(data[i]^k, -5)
		} else {
			data[i] = bits.RotateLeft8(data[i], 5) ^ k
		}
	}
}

// DecryptRecord implements [binarycrypt.RecordCipher].
func (x *xorCipher) DecryptRecord(record uint16, offset int64, data []byte) {
	x.record(record, offset, data, true)
}

// EncryptRecord implements [binarycrypt.RecordCipher].
func (x *xorCipher) EncryptRecord(record uint16, offset int64, data []byte) {
	x.record(record, offset, data, false)
}

// parseFilePass checks a password against the data of a FILEPASS record
// ([MS-XLS] 2.4.117) and returns the cipher of the records that follow it. An
// empty password tries [DefaultPassword]. A record of four bytes is taken as
// the XOR obfuscation of the older formats.
func parseFilePass(record []byte, password string) (recordCipher, error) {
	if len(record) < 4 {
		return nil, damagedErr("the FILEPASS record is truncated")
	}
	key, verifier := record[0:], record[2:]
	if len(record) != 4 {
		switch le.Uint16(record) {
		case 0:
			if len(record) < 6 {
				return nil, damagedErr("the FILEPASS record is truncated")
			}
			key, verifier = record[2:], record[4:]
		case 1:
			c, err := openHeader(record[2:], password)
			if err != nil {
				return nil, err
			}
			return c, nil
		default:
			return nil, unsupported("the FILEPASS record names an unknown kind of encryption")
		}
	}
	try := password
	if try == "" {
		try = DefaultPassword
	}
	pw := ansi(try)
	if len(pw) == 0 || xorKey(pw) != le.Uint16(key) || verifier16(pw) != le.Uint16(verifier) {
		return nil, wrongPassword(password)
	}
	return newXOR1(pw), nil
}

// newFilePass makes the data of a FILEPASS record for a workbook that is
// about to be written, and the cipher for its records: RC4 CryptoAPI unless
// [WithScheme] says [RC4] or [XOR]. The options of [newCipher] apply. The
// record goes right after the first BOF, and positions that the workbook
// stores (sheet offsets and indexes) must count it.
func newFilePass(password string, opts ...Option) ([]byte, recordCipher, error) {
	if newConfig(opts).scheme != XOR {
		c, header, err := newCipher(password, opts...)
		if err != nil {
			return nil, nil, err
		}
		return append([]byte{1, 0}, header...), c, nil
	}
	if err := checkNewPassword(password); err != nil {
		return nil, nil, err
	}
	x := newXOR1(ansi(password))
	b := le.AppendUint16([]byte{0, 0}, x.key)
	return le.AppendUint16(b, x.verifier), x, nil
}

// docStream names the streams of a binary text document that are encrypted
// ([MS-DOC] 2.2.6).
type docStream uint8

// The encrypted streams of a text document. tableStream is 0Table or 1Table,
// whichever the file information block names.
const (
	wordDocumentStream docStream = iota + 1
	tableStream
	dataStream
)

// documentCipher encrypts and decrypts the streams of a binary text document,
// in place. offset is the position of data in the stream. The bytes that the
// format leaves in the clear (the first 68 of WordDocument and the header at
// the start of the Table stream) are left alone.
type documentCipher interface {
	DecryptStream(s docStream, offset int64, data []byte)
	EncryptStream(s docStream, offset int64, data []byte)
	Info() Info
}

func clearPrefix(data []byte, offset, clear int64) ([]byte, int64) {
	if offset >= clear {
		return data, offset
	}
	n := min(clear-offset, int64(len(data)))
	return data[n:], offset + n
}

// DecryptStream implements [documentCipher].
func (c *rc4Cipher) DecryptStream(s docStream, offset int64, data []byte) {
	switch s {
	case wordDocumentStream:
		data, offset = clearPrefix(data, offset, fibClear)
	case tableStream:
		data, offset = clearPrefix(data, offset, int64(c.lKey))
	}
	c.cryptAt(data, offset, docBlock)
}

// EncryptStream implements [documentCipher].
func (c *rc4Cipher) EncryptStream(s docStream, offset int64, data []byte) {
	c.DecryptStream(s, offset, data)
}

// DecryptStream implements [documentCipher] with method 2 (2.3.7.6), which is
// its own inverse: a byte is left as it is when it, or the result, is zero.
func (x *xorCipher) DecryptStream(s docStream, offset int64, data []byte) {
	if s == wordDocumentStream {
		data, offset = clearPrefix(data, offset, fibClear)
	}
	for i, c := range data {
		if v := c ^ x.array[(offset+int64(i))&15]; c != 0 && v != 0 {
			data[i] = v
		}
	}
}

// EncryptStream implements [documentCipher].
func (x *xorCipher) EncryptStream(s docStream, offset int64, data []byte) {
	x.DecryptStream(s, offset, data)
}

// openDOC checks a password for a binary text document. lKey and obfuscated
// are the fields lKey and fObfuscated of the file information block, and table
// is the start of the Table stream, at least lKey bytes of it; an obfuscated
// document needs none. An empty password tries the default ones.
func openDOC(lKey uint32, obfuscated bool, table []byte, password string) (documentCipher, error) {
	if obfuscated {
		try := password
		if try == "" {
			try = DefaultPassword
		}
		// Readers accept either way of turning a password into bytes.
		for _, pw := range [][]byte{lowBytes(try), ansi(try)} {
			if len(pw) > 0 && key32(pw) == lKey {
				return newXOR2(pw), nil
			}
		}
		return nil, wrongPassword(password)
	}
	if lKey > maxLKey || int(lKey) > len(table) {
		return nil, damagedErr("the encryption header does not fit the Table stream")
	}
	c, err := openHeader(table[:lKey], password)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// newDOC makes what is needed to write an encrypted binary text document: the
// value of lKey, the header that starts the Table stream (empty for
// obfuscation) and the cipher. RC4 CryptoAPI is used unless [WithScheme] says
// [RC4] or [XOR]; only [XOR] sets fObfuscated.
func newDOC(password string, opts ...Option) (uint32, []byte, documentCipher, error) {
	if newConfig(opts).scheme != XOR {
		c, header, err := newCipher(password, opts...)
		if err != nil {
			return 0, nil, nil, err
		}
		return uint32(len(header)), header, c, nil
	}
	if err := checkNewPassword(password); err != nil {
		return 0, nil, nil, err
	}
	pw := lowBytes(password)
	return key32(pw), nil, newXOR2(pw), nil
}

// CryptPersist encrypts or decrypts a persist object of a presentation in
// place: its record header and data, 8+recLen bytes at the offset the persist
// directory gives ([MS-PPT] 2.3.7). The persist object identifier is the
// block number. The UserEditAtom, the persist directory and the
// CryptSession10Container record are not encrypted, and the Current User
// stream says whether the file is, by the header token 0xF3D1C4DF.
func (c *rc4Cipher) CryptPersist(id uint32, data []byte) { c.crypt(id, data) }

// CryptPicture encrypts or decrypts one field of a record of the Pictures
// stream in place: the record header, each identifier, the tag or metafile
// header and the picture data are each a field, and each starts block 0 anew.
func (c *rc4Cipher) CryptPicture(field []byte) { c.crypt(0, field) }

const summaryDescriptor = 16 // bytes of a descriptor before its name

// DecryptSummary reads an encrypted summary stream. It applies to CryptoAPI
// files whose [Info] says PropertiesEncrypted.
func (c *rc4Cipher) DecryptSummary(stream []byte) ([]binarycrypt.SummaryStream, error) {
	bad := damagedErr("the encrypted summary stream is damaged")
	if c.info.Scheme != CryptoAPI {
		return nil, unsupported("only CryptoAPI files have an encrypted summary stream")
	}
	if len(stream) < 12 {
		return nil, bad
	}
	// The two leading fields are encrypted as well (step 8 of 2.3.5.4).
	head := append([]byte{}, stream[:8]...)
	c.crypt(0, head)
	at, n := int64(le.Uint32(head)), int64(le.Uint32(head[4:]))
	if at < 8 || n < 4 || at+n > int64(len(stream)) {
		return nil, bad
	}
	dir := append([]byte{}, stream[at:at+n]...)
	c.crypt(0, dir)
	count := le.Uint32(dir)
	dir = dir[4:]
	if int64(count) > int64(len(dir)/summaryDescriptor) {
		return nil, bad
	}
	var out []binarycrypt.SummaryStream
	budget := int64(len(stream)) // the streams cannot add up to more
	for range count {
		if len(dir) < summaryDescriptor {
			return nil, bad
		}
		off, size := int64(le.Uint32(dir)), int64(le.Uint32(dir[4:]))
		block, chars, flags := le.Uint16(dir[8:]), int(dir[10]), dir[11]
		end := 16 + 2*(chars+1)
		if len(dir) < end || off < 8 || off+size > int64(len(stream)) || size > budget {
			return nil, bad
		}
		budget -= size
		name := make([]uint16, chars)
		for i := range name {
			name[i] = le.Uint16(dir[16+2*i:])
		}
		data := append([]byte{}, stream[off:off+size]...)
		c.crypt(uint32(block), data)
		out = append(out, binarycrypt.SummaryStream{Name: string(utf16.Decode(name)), Storage: flags&1 == 0, Data: data})
		dir = dir[end:]
	}
	return out, nil
}

// EncryptSummary makes an encrypted summary stream. The cipher's header must
// have been made with [withEncryptedProperties].
func (c *rc4Cipher) EncryptSummary(streams []binarycrypt.SummaryStream) ([]byte, error) {
	if c.info.Scheme != CryptoAPI {
		return nil, unsupported("only CryptoAPI files have an encrypted summary stream")
	}
	if len(streams) > 0xFFFF {
		return nil, invalid("too many streams")
	}
	out := make([]byte, 8)
	dir := le.AppendUint32(nil, uint32(len(streams)))
	for i, s := range streams {
		name := utf16.Encode([]rune(s.Name))
		if len(name) > 255 {
			return nil, invalid("a stream name is too long")
		}
		dir = le.AppendUint32(dir, uint32(len(out)))
		dir = le.AppendUint32(dir, uint32(len(s.Data)))
		dir = le.AppendUint16(dir, uint16(i))
		flags := byte(1) // a stream
		if s.Storage {
			flags = 0
		}
		dir = le.AppendUint32(append(dir, byte(len(name)), flags), 0)
		for _, u := range append(name, 0) {
			dir = le.AppendUint16(dir, u)
		}
		at := len(out)
		out = append(out, s.Data...)
		c.crypt(uint32(i), out[at:])
	}
	le.PutUint32(out, uint32(len(out)))
	le.PutUint32(out[4:], uint32(len(dir)))
	c.crypt(0, dir)
	c.crypt(0, out[:8])
	return append(out, dir...), nil
}
