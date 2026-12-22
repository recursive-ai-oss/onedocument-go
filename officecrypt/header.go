package officecrypt

import "unicode/utf16"

// The flags of an EncryptionHeader ([MS-OFFCRYPTO] 2.3.1).
const (
	flagCryptoAPI = 0x04
	flagDocProps  = 0x08 // the document properties are not encrypted
	flagExternal  = 0x10
	flagAES       = 0x20

	algRC4    = 0x6801
	algAES128 = 0x660E
	algAES192 = 0x660F
	algAES256 = 0x6610
	algSHA1   = 0x8004

	rc4CSP = "Microsoft Enhanced Cryptographic Provider v1.0"
	aesCSP = "Microsoft Enhanced RSA and AES Cryptographic Provider"
)

// cryptoHeader is what follows the version number in the binary encryption
// information of standard encryption and RC4 CryptoAPI: the flags, the
// EncryptionHeader (2.3.2) and the EncryptionVerifier (2.3.3).
type cryptoHeader struct {
	flags, algID, algIDHash, keySize uint32
	csp                              string
	salt, verifier, verifierHash     []byte
}

// parseHeader reads the part of the binary encryption information after the
// version. With external set it reads only the header of extensible
// encryption.
func parseHeader(b []byte, external bool) (*cryptoHeader, error) {
	short := damagedErr("the encryption header is truncated")
	if len(b) < 8 {
		return nil, short
	}
	h := &cryptoHeader{flags: le.Uint32(b)}
	size := int64(le.Uint32(b[4:]))
	if size < 32 || size > int64(len(b)-8) || size > 4096 {
		return nil, damagedErr("the encryption header has a bad size")
	}
	b = b[8:]
	inner := b[:size]
	if le.Uint32(inner[4:]) != 0 {
		return nil, damagedErr("the encryption header has a size extension")
	}
	h.flags = le.Uint32(inner)
	h.algID, h.algIDHash, h.keySize = le.Uint32(inner[8:]), le.Uint32(inner[12:]), le.Uint32(inner[16:])
	var name []uint16
	for p := inner[32:]; len(p) >= 2 && le.Uint16(p) != 0; p = p[2:] {
		name = append(name, le.Uint16(p))
	}
	h.csp = string(utf16.Decode(name))
	if external {
		return h, nil
	}
	// The verifier: salt size, salt, verifier, hash size, encrypted hash.
	v := b[size:]
	hashLen := 20
	if h.flags&flagAES != 0 {
		hashLen = 32
	}
	if len(v) < 40+hashLen {
		return nil, short
	}
	if le.Uint32(v) != 16 || le.Uint32(v[36:]) != 20 {
		return nil, damagedErr("the password verifier has a bad size")
	}
	h.salt, h.verifier, h.verifierHash = v[4:20], v[20:36], v[40:40+hashLen]
	return h, nil
}

// write appends the version, header and verifier.
func (h *cryptoHeader) write(major uint16) []byte {
	name := utf16le(h.csp + "\x00")
	provider := uint32(1)
	if h.flags&flagAES != 0 {
		provider = 0x18
	}
	b := le.AppendUint16(nil, major)
	b = le.AppendUint16(b, 2)
	for _, v := range []uint32{h.flags, uint32(32 + len(name)), h.flags, 0, h.algID, h.algIDHash, h.keySize, provider, 0, 0} {
		b = le.AppendUint32(b, v)
	}
	b = append(b, name...)
	b = le.AppendUint32(b, 16)
	b = append(append(b, h.salt...), h.verifier...)
	b = le.AppendUint32(b, 20)
	return append(b, h.verifierHash...)
}
