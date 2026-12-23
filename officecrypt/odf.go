package officecrypt

import (
	"bytes"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/subtle"
	"errors"
	"io"
	"math"

	"recursiveai.org/go/onecrypto/argon2"
	"recursiveai.org/go/onecrypto/legacy"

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

// maxODFKey is the longest key in bytes, that of Blowfish.
const maxODFKey = 56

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
	if size < 4 || size > maxODFKey || len(e.Salt) > 1024 {
		return nil, damagedErr("the key derivation parameters are out of range")
	}
	if a := e.Argon2id; a != nil {
		// The limits are checked here so that the error names ours; the same
		// ones are given to the derivation, whose own defaults are wider.
		if int64(a.Time) > int64(c.lim.MaxKDFPasses) {
			return nil, &diag.LimitError{Limit: "MaxKDFPasses", Max: int64(c.lim.MaxKDFPasses)}
		}
		if int64(a.Memory) > c.lim.MaxKDFMemory>>10 {
			return nil, &diag.LimitError{Limit: "MaxKDFMemory", Max: c.lim.MaxKDFMemory}
		}
		// Each may be within its bound while the two together still cost
		// minutes. Both fit 32 bits, so the product does not overflow.
		if uint64(a.Time)*uint64(a.Memory) > uint64(c.lim.MaxKDFWork) {
			return nil, &diag.LimitError{Limit: "MaxKDFWork", Max: c.lim.MaxKDFWork}
		}
		limits := argon2.Limits{
			MaxPasses: uint32(min(int64(c.lim.MaxKDFPasses), math.MaxUint32)),
			MaxMemory: uint32(min(max(c.lim.MaxKDFMemory>>10, 1), math.MaxUint32)),
			MaxKeyLen: maxODFKey,
		}
		key, err := limits.Key(start, e.Salt, argon2.Params{Passes: a.Time, Memory: a.Memory, Lanes: uint32(a.Threads)}, size)
		switch {
		case errors.Is(err, argon2.ErrLimit):
			return nil, unsupported("the key derivation parameters are beyond what is supported")
		case err != nil:
			return nil, damagedErr("the key derivation parameters are out of range")
		}
		return key, nil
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
// unnoticed here. [WithLimits] applies.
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
		b, err := legacy.NewBlowfish(key)
		if err != nil {
			return nil, damagedErr("the key length does not fit the cipher")
		}
		// The specification says 8-bit feedback and LibreOffice writes 64-bit,
		// so the checksum decides.
		for _, mode := range []func(legacy.Cipher, []byte) (cipher.Stream, error){legacy.NewCFBDecrypter, legacy.NewCFB8Decrypter} {
			s, err := mode(b, e.IV)
			if err != nil {
				return nil, damagedErr("the initialisation vector has a bad length")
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

// WithODFCipher chooses the form [EncryptODF] writes. The default,
// [ODFAES256GCM], is the current one of LibreOffice, with Argon2id. The two
// older forms derive their key with PBKDF2 and are read by older programs:
// [ODFAES256CBC] with a SHA-256 start key and checksum, and [ODFBlowfishCFB]
// with SHA-1 and 64-bit feedback. Neither detects damage beyond the first 1024
// bytes.
func WithODFCipher(cipher ODFCipher) Option {
	return option(func(c *config) { c.odfCipher = cipher })
}

// ODFCipherOf is the form that opts make [EncryptODF] write.
func ODFCipherOf(opts ...Option) ODFCipher {
	if c := newConfig(opts).odfCipher; c != 0 {
		return c
	}
	return ODFAES256GCM
}

// odfIterations is the PBKDF2 count of the older forms, as LibreOffice writes
// it. [WithSpinCount] replaces it.
const odfIterations = 100_000

// EncryptODF encrypts one entry of an OpenDocument package as LibreOffice
// does: by default with AES-256-GCM, under a key that Argon2id (3 passes, 64
// MiB, 4 lanes) derives from the SHA-256 of the password. data is the entry
// already compressed, as [ODFEntry.Decrypt] returns it. It returns what the
// manifest has to say and the bytes to store. [WithODFCipher], [WithSpinCount]
// and [WithRandom] apply.
func EncryptODF(password string, data []byte, opts ...Option) (*ODFEntry, []byte, error) {
	if password == "" {
		return nil, nil, invalid("the password is empty")
	}
	c := newConfig(opts)
	iterations := odfIterations
	if c.spin > 0 {
		iterations = c.spin
	}
	var e *ODFEntry
	switch c.odfCipher {
	case 0, ODFAES256GCM:
		e = &ODFEntry{Cipher: ODFAES256GCM, StartKeyHash: crypto.SHA256, KeySize: 32, IV: make([]byte, 12),
			Argon2id: &Argon2Params{Time: 3, Memory: 1 << 16, Threads: 4}}
	case ODFAES256CBC:
		e = &ODFEntry{Cipher: ODFAES256CBC, StartKeyHash: crypto.SHA256, KeySize: 32, IV: make([]byte, aes.BlockSize),
			Iterations: iterations, ChecksumHash: crypto.SHA256}
	case ODFBlowfishCFB:
		e = &ODFEntry{Cipher: ODFBlowfishCFB, StartKeyHash: crypto.SHA1, KeySize: 16, IV: make([]byte, 8),
			Iterations: iterations, ChecksumHash: crypto.SHA1}
	default:
		return nil, nil, unsupported("the cipher is not supported")
	}
	e.Salt = make([]byte, 16)
	for _, b := range [][]byte{e.Salt, e.IV} {
		if _, err := io.ReadFull(c.random, b); err != nil {
			return nil, nil, err
		}
	}
	if e.ChecksumHash != 0 {
		e.Checksum = digest(e.ChecksumHash, data[:min(len(data), 1024)])
	}
	key, err := e.key(&c, password)
	if err != nil {
		return nil, nil, err
	}
	if e.Cipher == ODFBlowfishCFB {
		b, err := legacy.NewBlowfish(key)
		if err != nil {
			return nil, nil, err
		}
		// CFB with the whole block fed back. onecrypto offers only the
		// decrypting side of its legacy modes, and on the first block of a
		// stream the two directions are the same: the data XOR the encrypted
		// IV. So each block is a stream of its own, with the ciphertext before
		// it as the IV.
		out, register := make([]byte, len(data)), e.IV
		for at := 0; at < len(data); at += b.BlockSize() {
			s, err := legacy.NewCFBDecrypter(b, register)
			if err != nil {
				return nil, nil, err
			}
			end := min(at+b.BlockSize(), len(data))
			s.XORKeyStream(out[at:end], data[at:end])
			register = out[at:end]
		}
		return e, out, nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	if e.Cipher == ODFAES256CBC {
		// XML Encryption padding: the last byte counts the bytes added.
		pad := aes.BlockSize - len(data)%aes.BlockSize
		out := append(bytes.Clone(data), bytes.Repeat([]byte{byte(pad)}, pad)...)
		cipher.NewCBCEncrypter(block, e.IV).CryptBlocks(out, out)
		return e, out, nil
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	// The stored entry is the nonce, the ciphertext and the tag.
	return e, gcm.Seal(bytes.Clone(e.IV), e.IV, data, nil), nil
}
