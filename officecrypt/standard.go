package officecrypt

import (
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/subtle"
)

const standardSpin = 50_000 // fixed by [MS-OFFCRYPTO] 2.3.4.7

type standard struct {
	major, minor uint16
	h            *cryptoHeader
	bits         int
}

func (s *standard) info() Info {
	return Info{Scheme: Standard, Major: s.major, Minor: s.minor, Cipher: "AES", KeyBits: s.bits, Hash: crypto.SHA1, Chaining: "ECB",
		SpinCount: standardSpin, PropertiesEncrypted: true}
}

func parseStandard(b []byte) (*standard, error) {
	h, err := parseHeader(b, false)
	if err != nil {
		return nil, err
	}
	if h.flags&flagAES == 0 {
		return nil, unsupported("standard encryption without AES is not supported")
	}
	s := &standard{h: h}
	switch h.algID {
	case 0, algAES128:
		s.bits = 128
	case algAES192:
		s.bits = 192
	case algAES256:
		s.bits = 256
	default:
		return nil, unsupported("the file is encrypted with a cipher that is not supported")
	}
	if h.keySize != 0 && h.keySize != uint32(s.bits) {
		return nil, damagedErr("the key length does not fit the cipher")
	}
	if h.algIDHash != 0 && h.algIDHash != algSHA1 {
		return nil, unsupported("the file is encrypted with a hash that is not supported")
	}
	return s, nil
}

// key derives the key from a password (2.3.4.7).
func (s *standard) key(ctx context.Context, password string) (cipher.Block, error) {
	h, err := spin(ctx, crypto.SHA1, digest(crypto.SHA1, s.h.salt, utf16le(password)), standardSpin, true)
	if err != nil {
		return nil, err
	}
	h = digest(crypto.SHA1, h, le32(0))
	var derived []byte
	for _, pad := range []byte{0x36, 0x5C} {
		var buf [64]byte
		for i := range buf {
			buf[i] = pad
		}
		for i, c := range h {
			buf[i] ^= c
		}
		derived = append(derived, digest(crypto.SHA1, buf[:])...)
	}
	return aes.NewCipher(derived[:s.bits/8])
}

func (s *standard) unlock(ctx context.Context, password string) (cipher.Block, error) {
	b, err := s.key(ctx, password)
	if err != nil {
		return nil, err
	}
	verifier := append([]byte{}, s.h.verifier...)
	hash := append([]byte{}, s.h.verifierHash...)
	ecb(b, verifier, true)
	ecb(b, hash, true)
	if subtle.ConstantTimeCompare(digest(crypto.SHA1, verifier), hash[:20]) != 1 {
		return nil, wrongPassword(password)
	}
	return b, nil
}

func newStandard(ctx context.Context, c *config, password string) (cipher.Block, []byte, error) {
	bits := c.keyBits
	if bits == 0 {
		bits = 128
	}
	alg, ok := map[int]uint32{128: algAES128, 192: algAES192, 256: algAES256}[bits]
	if !ok {
		return nil, nil, invalid("an AES key has 128, 192 or 256 bits")
	}
	rnd, err := c.randomBytes(32)
	if err != nil {
		return nil, nil, err
	}
	s := &standard{bits: bits, h: &cryptoHeader{flags: flagCryptoAPI | flagAES, algID: alg, algIDHash: algSHA1,
		keySize: uint32(bits), csp: aesCSP, salt: rnd[:16]}}
	b, err := s.key(ctx, password)
	if err != nil {
		return nil, nil, err
	}
	s.h.verifier = append([]byte{}, rnd[16:]...)
	s.h.verifierHash = make([]byte, 32)
	copy(s.h.verifierHash, digest(crypto.SHA1, s.h.verifier))
	ecb(b, s.h.verifier, false)
	ecb(b, s.h.verifierHash, false)
	return b, s.h.write(3), nil
}
