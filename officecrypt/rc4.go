package officecrypt

import (
	"crypto"
	"crypto/rc4"
	"crypto/subtle"
	"strconv"
)

// Cipher encrypts and decrypts the parts of a binary file protected with RC4
// or RC4 CryptoAPI. RC4 is its own inverse, so one operation does both. A
// Cipher remembers its place in the key stream to make sequential records
// cheap, so it must not be used by several goroutines at once.
//
// Neither scheme detects changed ciphertext, and both leave parts of the file
// (record headers, some streams) in the clear.
type rc4Cipher struct {
	info   Info
	secret []byte // H1 cut to five bytes (RC4), or H0 (CryptoAPI)
	lKey   int    // length of the header the cipher was made from or for

	stream *rc4.Cipher
	block  uint32
	pos    int64
}

// Info says how the file is encrypted.
func (c *rc4Cipher) Info() Info { return c.info }

// key derives the key of one block ([MS-OFFCRYPTO] 2.3.5.2 and 2.3.6.2).
func (c *rc4Cipher) key(block uint32) []byte {
	if c.info.Scheme == RC4 {
		return digest(crypto.MD5, c.secret, le32(block))
	}
	k := digest(crypto.SHA1, c.secret, le32(block))[:c.info.KeyBits/8]
	if c.info.KeyBits == 40 {
		k = append(k, make([]byte, 11)...)
	}
	return k
}

func (c *rc4Cipher) newStream(block uint32) *rc4.Cipher {
	s, err := rc4.NewCipher(c.key(block))
	if err != nil {
		panic("officecrypt: " + err.Error()) // keys have 5 to 16 bytes
	}
	return s
}

// crypt runs a block's key stream over data from its start.
func (c *rc4Cipher) crypt(block uint32, data []byte) { c.newStream(block).XORKeyStream(data, data) }

// cryptAt treats data as the bytes at offset off of a stream whose key changes
// every size bytes.
func (c *rc4Cipher) cryptAt(data []byte, off, size int64) {
	var skip [1024]byte
	for len(data) > 0 {
		block, within := uint32(off/size), off%size
		if c.stream == nil || c.block != block || c.pos > within {
			c.stream, c.block, c.pos = c.newStream(block), block, 0
		}
		for c.pos < within {
			n := min(within-c.pos, int64(len(skip)))
			c.stream.XORKeyStream(skip[:n], skip[:n])
			c.pos += n
		}
		n := min(int64(len(data)), size-within)
		c.stream.XORKeyStream(data[:n], data[:n])
		c.pos += n
		data, off = data[n:], off+n
	}
}

// binaryHeader is the encryption header of a binary file: the RC4 header
// (2.3.6.1) or the CryptoAPI one (2.3.5.1).
type binaryHeader struct {
	info                         Info
	salt, verifier, verifierHash []byte
}

func parseBinaryHeader(b []byte) (*binaryHeader, error) {
	if len(b) < 4 {
		return nil, damagedErr("the encryption header is truncated")
	}
	major, minor := le.Uint16(b), le.Uint16(b[2:])
	switch {
	case major == 1 && minor == 1:
		if len(b) < 52 {
			return nil, damagedErr("the encryption header is truncated")
		}
		return &binaryHeader{info: Info{Scheme: RC4, Major: major, Minor: minor, Cipher: "RC4", KeyBits: 40, Hash: crypto.MD5},
			salt: b[4:20], verifier: b[20:36], verifierHash: b[36:52]}, nil
	case major >= 2 && major <= 4 && minor == 2:
		h, err := parseHeader(b[4:], false)
		if err != nil {
			return nil, err
		}
		if h.flags&(flagCryptoAPI|flagAES|flagExternal) != flagCryptoAPI || h.algID != 0 && h.algID != algRC4 {
			return nil, unsupported("only RC4 is supported in binary files")
		}
		if h.algIDHash != 0 && h.algIDHash != algSHA1 {
			return nil, unsupported("the file is encrypted with a hash that is not supported")
		}
		bits := h.keySize
		if bits == 0 {
			bits = 40
		}
		if bits < 40 || bits > 128 || bits%8 != 0 {
			return nil, damagedErr("the RC4 key length is outside 40 to 128 bits")
		}
		return &binaryHeader{info: Info{Scheme: CryptoAPI, Major: major, Minor: minor, Cipher: "RC4", KeyBits: int(bits), Hash: crypto.SHA1,
			PropertiesEncrypted: h.flags&flagDocProps == 0},
			salt: h.salt, verifier: h.verifier, verifierHash: h.verifierHash}, nil
	}
	return nil, unsupported("the version " + strconv.Itoa(int(major)) + "." + strconv.Itoa(int(minor)) + " of the encryption header is not supported")
}

func rc4Secret(scheme Scheme, password string, salt []byte) []byte {
	if scheme == CryptoAPI {
		return digest(crypto.SHA1, salt, utf16le(password))
	}
	h0 := digest(crypto.MD5, utf16le(password))
	var buf []byte
	for range 16 {
		buf = append(append(buf, h0[:5]...), salt...)
	}
	return digest(crypto.MD5, buf)[:5]
}

// openHeader checks a password against the encryption header of a binary file
// and returns its cipher. The header is what follows wEncryptionType in the
// FILEPASS record of a workbook ([parseFilePass] takes the whole record), the
// first lKey bytes of the Table stream of a text document ([openDOC]), or the
// data of the CryptSession10Container record of a presentation.
//
// An empty password tries [DefaultPassword] and then
// [DefaultPresentationPassword]. A wrong one is an error matching
// [diag.ErrPassword].
func openHeader(header []byte, password string) (*rc4Cipher, error) {
	h, err := parseBinaryHeader(header)
	if err != nil {
		return nil, err
	}
	tries := []string{password}
	if password == "" {
		tries = []string{DefaultPassword, DefaultPresentationPassword}
	}
	for _, try := range tries {
		c := &rc4Cipher{info: h.info, secret: rc4Secret(h.info.Scheme, try, h.salt), lKey: len(header)}
		// The verifier and its hash are one run of the key stream.
		b := append(append([]byte{}, h.verifier...), h.verifierHash...)
		c.crypt(0, b)
		hash := crypto.MD5
		if h.info.Scheme == CryptoAPI {
			hash = crypto.SHA1
		}
		if subtle.ConstantTimeCompare(digest(hash, b[:16]), b[16:]) == 1 {
			return c, nil
		}
	}
	return nil, wrongPassword(password)
}

// newCipher makes the cipher and the encryption header for a binary file that
// is about to be written: RC4 CryptoAPI with 128-bit keys, unless the options
// say otherwise. [WithScheme], [WithKeyBits], [withEncryptedProperties] and
// [WithRandom] apply.
func newCipher(password string, opts ...Option) (*rc4Cipher, []byte, error) {
	cfg := newConfig(opts)
	if err := checkNewPassword(password); err != nil {
		return nil, nil, err
	}
	rnd, err := cfg.randomBytes(32)
	if err != nil {
		return nil, nil, err
	}
	salt, verifier := rnd[:16], rnd[16:]
	switch cfg.scheme {
	case RC4:
		c := &rc4Cipher{info: Info{Scheme: RC4, Cipher: "RC4", KeyBits: 40, Hash: crypto.MD5},
			secret: rc4Secret(RC4, password, salt), lKey: 52}
		sealed := append(append([]byte{}, verifier...), digest(crypto.MD5, verifier)...)
		c.crypt(0, sealed)
		header := append([]byte{1, 0, 1, 0}, salt...)
		return c, append(header, sealed...), nil
	case Unencrypted, CryptoAPI:
		bits := cfg.keyBits
		if bits == 0 {
			bits = 128
		}
		if bits < 40 || bits > 128 || bits%8 != 0 {
			return nil, nil, invalid("an RC4 key has 40 to 128 bits in steps of 8")
		}
		c := &rc4Cipher{info: Info{Scheme: CryptoAPI, Cipher: "RC4", KeyBits: bits, Hash: crypto.SHA1,
			PropertiesEncrypted: cfg.properties}, secret: rc4Secret(CryptoAPI, password, salt)}
		sealed := append(append([]byte{}, verifier...), digest(crypto.SHA1, verifier)...)
		c.crypt(0, sealed)
		h := &cryptoHeader{flags: flagCryptoAPI, algID: algRC4, algIDHash: algSHA1, keySize: uint32(bits),
			csp: rc4CSP, salt: salt, verifier: sealed[:16], verifierHash: sealed[16:]}
		if !cfg.properties {
			h.flags |= flagDocProps
		}
		header := h.write(4)
		c.lKey = len(header)
		return c, header, nil
	}
	return nil, nil, invalid("a binary file is encrypted with RC4 or RC4 CryptoAPI")
}
