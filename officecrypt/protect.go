package officecrypt

import (
	"context"
	"crypto"
	"crypto/subtle"
	"encoding/hex"
	"strings"
)

// Write protection stores a hash of a password so that an application can
// decide whether to stop enforcing a restriction. It protects nothing: the
// content is readable, and whoever can edit the file can remove it.

// PasswordHash is the salted, iterated hash that Office Open XML stores for
// write protection and for sheet, workbook, document and range protection, in
// the attributes algorithmName, saltValue, spinCount and hashValue
// ([MS-OFFCRYPTO] 2.4.2.4).
type PasswordHash struct {
	// Algorithm is the algorithmName attribute, such as "SHA-512".
	Algorithm string
	// Salt and Value are saltValue and hashValue, decoded.
	Salt, Value []byte
	// SpinCount is the number of iterations.
	SpinCount int
}

// NewPasswordHash hashes a password with a new 16-byte salt, SHA-512 and
// 100,000 iterations. [WithHash], [WithSpinCount] and [WithRandom] apply.
func NewPasswordHash(password string, opts ...Option) (PasswordHash, error) {
	c := newConfig(opts)
	h, count := c.hash, c.spin
	if h == 0 {
		h = crypto.SHA512
	}
	if count == 0 {
		count = 100_000
	}
	label := hashLabel(h)
	if label == "" {
		return PasswordHash{}, invalid("the hash is not one the formats name")
	}
	if h != crypto.MD5 {
		label = "SHA-" + strings.TrimPrefix(label, "SHA")
	}
	if count < 0 || count > agileMaxSpin {
		return PasswordHash{}, invalid("the spin count is outside 0 to 10,000,000")
	}
	salt, err := c.randomBytes(16)
	if err != nil {
		return PasswordHash{}, err
	}
	value, err := spin(context.Background(), h, digest(h, salt, utf16le(password)), count, false)
	if err != nil {
		return PasswordHash{}, err
	}
	return PasswordHash{Algorithm: label, Salt: salt, Value: value, SpinCount: count}, nil
}

func (p PasswordHash) check(c *config, password string, input []byte) (bool, error) {
	h, ok := hashNames[strings.ToUpper(p.Algorithm)]
	if !ok {
		return false, unsupported("the password hash " + p.Algorithm + " is not supported")
	}
	if err := c.checkSpin(int64(p.SpinCount)); err != nil {
		return false, err
	}
	if p.SpinCount < 0 || len(p.Salt) > 1<<16 || len(p.Value) != h.Size() {
		return false, damagedErr("the stored password hash is damaged")
	}
	var first []byte
	if input == nil {
		first = digest(h, p.Salt, utf16le(password))
	} else {
		first = digest(h, p.Salt, input)
	}
	sum, err := spin(context.Background(), h, first, p.SpinCount, false)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(sum, p.Value) == 1, nil
}

// Verify checks a password. It returns nil if it is the one, an error matching
// [diag.ErrPassword] if not, and [diag.ErrUnsupported] for MD2, MD4, RIPEMD
// and Whirlpool, which the formats name and the standard library lacks.
// [WithLimits] applies.
func (p PasswordHash) Verify(password string, opts ...Option) error {
	c := newConfig(opts)
	ok, err := p.check(&c, password, nil)
	if err == nil && !ok {
		err = wrongPassword(password)
	}
	return err
}

// wordInput is what a text document's older spelling hashes: the 32-bit key of
// the binary formats with its bytes reversed, written as upper-case hex in
// UTF-16 ([MS-OE376] 2.1.410).
func wordInput(key uint32) []byte {
	return utf16le(strings.ToUpper(hex.EncodeToString(le32(key))))
}

// VerifyDocument is [PasswordHash.Verify] for the older spelling of document and
// write protection that Word writes: the attributes cryptAlgorithmSid,
// cryptSpinCount, salt and hash, whose algorithm [HashAlgorithmName] names.
// Only the first 15 characters of a password count.
func (p PasswordHash) VerifyDocument(password string, opts ...Option) error {
	c := newConfig(opts)
	for _, key := range []uint32{DocumentPasswordKey(password), key32(ansi(password))} {
		ok, err := p.check(&c, password, wordInput(key))
		if err != nil || ok {
			return err
		}
	}
	return wrongPassword(password)
}

// NewDocumentPasswordHash is [NewPasswordHash] for the spelling that
// [PasswordHash.VerifyDocument] checks.
func NewDocumentPasswordHash(password string, opts ...Option) (PasswordHash, error) {
	p, err := NewPasswordHash(password, opts...)
	if err != nil {
		return p, err
	}
	h := hashNames[p.Algorithm]
	p.Value, err = spin(context.Background(), h, digest(h, p.Salt, wordInput(DocumentPasswordKey(password))), p.SpinCount, false)
	return p, err
}

// HashAlgorithmName translates a cryptAlgorithmSid attribute (ECMA-376 Part 4,
// 14.8.1) into the name [PasswordHash] takes; "" for a value that names no
// hash.
func HashAlgorithmName(sid int) string {
	return map[int]string{1: "MD2", 2: "MD4", 3: "MD5", 4: "SHA-1", 6: "RIPEMD-128", 7: "RIPEMD-160",
		12: "SHA-256", 13: "SHA-384", 14: "SHA-512"}[sid]
}

// SpreadsheetPasswordHash is the 16-bit verifier that the password attribute
// of spreadsheet protection and the Password and FILESHARING records of binary
// workbooks hold ([MS-OFFCRYPTO] 2.3.7.1). It is trivial to find another
// password with the same value.
func SpreadsheetPasswordHash(password string) uint16 { return verifier16(ansi(password)) }

// DocumentPasswordKey is the 32-bit key of a password in binary text documents
// ([MS-OFFCRYPTO] 2.3.7.4), used for their obfuscation and protection; 0 for
// the empty password.
func DocumentPasswordKey(password string) uint32 { return key32(lowBytes(password)) }
