package officecrypt

import (
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/subtle"

	"recursiveai.org/go/onedocument/diag"
)

// OpenDocument encrypts each entry of a package by itself, and the manifest
// says how (OpenDocument 1.3 Part 2, 4.4 and chapter 6). The entry is
// compressed first and stored; what [ODFEntry.Decrypt] returns is therefore a
// raw deflate stream.

// ODFCipher is the algorithm of an encrypted OpenDocument entry.
type ODFCipher uint8

// The ciphers of OpenDocument.
const (
	ODFBlowfishCFB ODFCipher = iota + 1
	ODFAES256CBC
	ODFAES256GCM
)

// ODFEntry is the encryption data of one manifest entry, decoded.
type ODFEntry struct {
	Cipher ODFCipher
	// StartKeyHash turns the password into the start key: SHA-1 or SHA-256.
	// Zero means SHA-1.
	StartKeyHash crypto.Hash
	// KeySize is the length of the derived key in bytes. Zero means 16 for
	// Blowfish and 32 for AES.
	KeySize  int
	Salt, IV []byte
	// Iterations is the count of PBKDF2 with HMAC-SHA-1, used when Argon2id is
	// nil.
	Iterations int
	Argon2id   *Argon2Params
	// ChecksumHash and Checksum are the checksum over the first 1024 bytes of
	// the plaintext. AES-GCM authenticates itself and needs none.
	ChecksumHash crypto.Hash
	Checksum     []byte
}

// Argon2Params are the parameters of the Argon2id key derivation.
type Argon2Params struct {
	Time, Memory uint32 // passes, and memory in KiB
	Threads      uint8
}

// ODFAlgorithms supplies the two algorithms of OpenDocument that the standard
// library lacks. A nil function makes the entries that need it unsupported.
type ODFAlgorithms struct {
	Argon2id func(password, salt []byte, time, memory uint32, threads uint8, keyLen int) ([]byte, error)
	// Blowfish returns a Blowfish stream in CFB mode, with 8-bit feedback when
	// cfb8 is set and 64-bit feedback otherwise. The specification says 8 and
	// LibreOffice writes 64, so both are tried.
	Blowfish func(key, iv []byte, cfb8, decrypt bool) (cipher.Stream, error)
}

// WithODFAlgorithms provides the algorithms for [ODFEntry.Decrypt].
func WithODFAlgorithms(a ODFAlgorithms) Option { return option(func(c *config) { c.odf = a }) }

func (e *ODFEntry) key(c *config, password string) ([]byte, error) {
	start := digest(crypto.SHA1, []byte(password))
	if e.StartKeyHash == crypto.SHA256 {
		start = digest(crypto.SHA256, []byte(password))
	} else if e.StartKeyHash != 0 && e.StartKeyHash != crypto.SHA1 {
		return nil, unsupported("the start key hash is not supported")
	}
	size := e.KeySize
	if size == 0 {
		size = 32
		if e.Cipher == ODFBlowfishCFB {
			size = 16
		}
	}
	if size < 4 || size > 56 || len(e.Salt) > 1024 {
		return nil, damagedErr("the key derivation parameters are out of range")
	}
	if a := e.Argon2id; a != nil {
		if err := c.checkSpin(int64(a.Time)); err != nil {
			return nil, err
		}
		if int64(a.Memory) > c.lim.MaxKDFMemory>>10 {
			return nil, &diag.LimitError{Limit: "MaxKDFMemory", Max: c.lim.MaxKDFMemory}
		}
		if a.Time == 0 || a.Threads == 0 || a.Memory < 8*uint32(a.Threads) {
			return nil, damagedErr("the key derivation parameters are out of range")
		}
		if c.odf.Argon2id == nil {
			return nil, unsupported("Argon2id is not available")
		}
		return c.odf.Argon2id(start, e.Salt, a.Time, a.Memory, a.Threads, size)
	}
	if err := c.checkSpin(int64(e.Iterations)); err != nil {
		return nil, err
	}
	if e.Iterations < 1 {
		return nil, damagedErr("the key derivation parameters are out of range")
	}
	return pbkdf2.Key(sha1.New, string(start), e.Salt, e.Iterations, size)
}

func (e *ODFEntry) matches(plain []byte) (bool, error) {
	if e.ChecksumHash != crypto.SHA1 && e.ChecksumHash != crypto.SHA256 {
		return false, unsupported("the checksum algorithm is not supported")
	}
	sum := digest(e.ChecksumHash, plain[:min(len(plain), 1024)])
	return subtle.ConstantTimeCompare(sum, e.Checksum) == 1, nil
}

// Decrypt returns the plaintext of an entry, still compressed. A password that
// fails the checksum, or the authentication of AES-GCM, is an error matching
// [diag.ErrPassword]; under CBC and CFB that cannot be told from damage.
// Those two modes only check the first 1024 bytes, so later changes go
// unnoticed here. [WithLimits] and [WithODFAlgorithms] apply.
func (e *ODFEntry) Decrypt(password string, data []byte, opts ...Option) ([]byte, error) {
	c := newConfig(opts)
	key, err := e.key(&c, password)
	if err != nil {
		return nil, err
	}
	switch e.Cipher {
	case ODFAES256CBC:
		if len(data) == 0 || len(data)%aes.BlockSize != 0 || len(e.IV) != aes.BlockSize {
			return nil, damagedErr("the encrypted entry has a bad length")
		}
		b, err := aes.NewCipher(key)
		if err != nil {
			return nil, damagedErr("the key length does not fit the cipher")
		}
		out := make([]byte, len(data))
		cipher.NewCBCDecrypter(b, e.IV).CryptBlocks(out, data)
		// XML Encryption padding: the last byte counts the bytes added.
		if n := int(out[len(out)-1]); n >= 1 && n <= aes.BlockSize {
			if ok, err := e.matches(out[:len(out)-n]); err != nil || ok {
				return out[:len(out)-n], err
			}
		}
		if ok, err := e.matches(out); err != nil || ok {
			return out, err
		}
	case ODFAES256GCM:
		b, err := aes.NewCipher(key)
		if err != nil {
			return nil, damagedErr("the key length does not fit the cipher")
		}
		g, err := cipher.NewGCM(b)
		if err != nil {
			return nil, err
		}
		// The entry is the nonce, the ciphertext and the tag.
		if len(data) < g.NonceSize()+g.Overhead() {
			return nil, damagedErr("the encrypted entry is truncated")
		}
		if out, err := g.Open(nil, data[:g.NonceSize()], data[g.NonceSize():], nil); err == nil {
			return out, nil
		}
	case ODFBlowfishCFB:
		if c.odf.Blowfish == nil {
			return nil, unsupported("Blowfish is not available")
		}
		for _, cfb8 := range []bool{false, true} {
			s, err := c.odf.Blowfish(key, e.IV, cfb8, true)
			if err != nil {
				return nil, err
			}
			out := make([]byte, len(data))
			s.XORKeyStream(out, data)
			if ok, err := e.matches(out); err != nil || ok {
				return out, err
			}
		}
	default:
		return nil, unsupported("the cipher is not supported")
	}
	return nil, wrongPassword(password)
}
