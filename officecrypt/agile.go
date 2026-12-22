package officecrypt

import (
	"bytes"
	"context"
	"crypto"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"io"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

const (
	nsEncryption  = "http://schemas.microsoft.com/office/2006/encryption"
	nsPassword    = "http://schemas.microsoft.com/office/2006/keyEncryptor/password"
	nsCertificate = "http://schemas.microsoft.com/office/2006/keyEncryptor/certificate"

	agileMaxSpin = 10_000_000 // ST_SpinCount (2.3.4.10)
	segmentLen   = 4096       // 2.3.4.15
)

// The block keys of 2.3.4.13 and 2.3.4.14.
var (
	blockVerifierInput = []byte{0xfe, 0xa7, 0xd2, 0x76, 0x3b, 0x4b, 0x9e, 0x79}
	blockVerifierValue = []byte{0xd7, 0xaa, 0x0f, 0x6d, 0x30, 0x61, 0x34, 0x4e}
	blockKeyValue      = []byte{0x14, 0x6e, 0x0b, 0xe7, 0xab, 0xac, 0xd0, 0xd6}
	blockHMACKey       = []byte{0x5f, 0xb2, 0xad, 0x01, 0x0c, 0xb9, 0xe1, 0xf6}
	blockHMACValue     = []byte{0xa0, 0x67, 0x7f, 0x02, 0xb2, 0x2c, 0x84, 0x33}
)

// keyData is the set of parameters that the keyData and encryptedKey elements
// share.
type keyData struct {
	blockSize, keyBits int
	cipher             string
	cfb                bool
	hash               crypto.Hash
	salt               []byte
}

type agile struct {
	data, pw           keyData
	spin               int
	verifierInput      []byte
	verifierValue      []byte
	keyValue           []byte
	hmacKey, hmacValue []byte // nil when the file has no integrity data
}

func (a *agile) info() Info {
	chaining := "CBC"
	if a.data.cfb {
		chaining = "CFB"
	}
	return Info{Scheme: Agile, Major: 4, Minor: 4, Cipher: cipherName(a.data.cipher), KeyBits: a.data.keyBits, Hash: a.pw.hash,
		Chaining: chaining, SpinCount: a.spin, Integrity: a.hmacValue != nil, PropertiesEncrypted: true}
}

// attrs reads the attributes of the element the XML reader is on.
type attrs struct {
	x   *markup.Reader
	err error
}

func (a *attrs) str(name string) string {
	v, ok := a.x.Attr("", name)
	if !ok && a.err == nil {
		a.err = damagedErr("the encryption descriptor lacks " + name)
	}
	return string(v)
}

func (a *attrs) num(name string, lo, hi int64) int {
	n, err := strconv.ParseInt(a.str(name), 10, 64)
	if (err != nil || n < lo || n > hi) && a.err == nil {
		a.err = damagedErr("the encryption descriptor has a bad " + name)
	}
	return int(n)
}

func (a *attrs) bytes(name string) []byte {
	b, err := base64.StdEncoding.DecodeString(a.str(name))
	if (err != nil || len(b) == 0 || len(b) > 1<<16) && a.err == nil {
		a.err = damagedErr("the encryption descriptor has a bad " + name)
	}
	return b
}

func (a *attrs) keyData() keyData {
	k := keyData{
		blockSize: a.num("blockSize", 2, 4096),
		keyBits:   a.num("keyBits", 8, 4096),
		cipher:    a.str("cipherAlgorithm"),
		salt:      a.bytes("saltValue"),
	}
	if size := a.num("saltSize", 1, 1<<16); size != len(k.salt) && a.err == nil {
		a.err = damagedErr("a salt has the wrong size")
	}
	switch a.str("cipherChaining") {
	case "ChainingModeCBC":
	case "ChainingModeCFB":
		k.cfb = true
	default:
		if a.err == nil {
			a.err = unsupported("the file is encrypted with a chaining mode that is not supported")
		}
	}
	hash, ok := hashNames[a.str("hashAlgorithm")]
	if !ok && a.err == nil {
		a.err = unsupported("the file is encrypted with a hash that is not supported")
	}
	k.hash = hash
	if size := a.num("hashSize", 1, 1<<16); ok && size != hash.Size() && a.err == nil {
		a.err = damagedErr("a hash has the wrong size")
	}
	// The block size has to be the cipher's own.
	if a.err == nil {
		b, err := newBlock(k.cipher, make([]byte, k.keyBits/8))
		switch {
		case err != nil:
			a.err = err
		case k.keyBits%8 != 0 || b.BlockSize() != k.blockSize:
			a.err = damagedErr("the block or key size does not fit the cipher")
		}
	}
	return k
}

// parseAgile reads the XML of an agile EncryptionInfo stream (2.3.4.10).
func parseAgile(b []byte, c *config) (*agile, error) {
	x := markup.NewReader(bytes.NewReader(b), markup.WithLimits(c.lim), markup.WithPart("EncryptionInfo"))
	a := &agile{}
	var haveData, haveKey, otherEncryptor bool
	for {
		ev, err := x.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			if errors.Is(err, diag.ErrLimit) {
				return nil, err
			}
			return nil, damagedErr("the encryption descriptor is not well-formed XML")
		}
		if ev != markup.StartElement {
			continue
		}
		at := &attrs{x: x}
		switch {
		case x.Is(nsEncryption, "keyData") && !haveData:
			haveData, a.data = true, at.keyData()
		case x.Is(nsEncryption, "dataIntegrity"):
			a.hmacKey, a.hmacValue = at.bytes("encryptedHmacKey"), at.bytes("encryptedHmacValue")
		case x.Is(nsPassword, "encryptedKey") && !haveKey:
			haveKey, a.pw = true, at.keyData()
			a.spin = at.num("spinCount", 0, 1<<31-1)
			a.verifierInput = at.bytes("encryptedVerifierHashInput")
			a.verifierValue = at.bytes("encryptedVerifierHashValue")
			a.keyValue = at.bytes("encryptedKeyValue")
		case x.Is(nsCertificate, "encryptedKey"):
			otherEncryptor = true
		}
		if at.err != nil {
			return nil, at.err
		}
	}
	switch {
	case !haveKey && otherEncryptor:
		return nil, unsupported("the file can only be opened with a certificate")
	case !haveData || !haveKey:
		return nil, damagedErr("the encryption descriptor is incomplete")
	}
	if err := c.checkSpin(int64(a.spin)); err != nil {
		return nil, err
	}
	if a.spin > agileMaxSpin {
		return nil, damagedErr("the spin count is larger than the format allows")
	}
	blocked := func(v []byte, atLeast int) bool {
		return len(v)%a.pw.blockSize == 0 && len(v) >= atLeast
	}
	if !blocked(a.verifierInput, len(a.pw.salt)) || !blocked(a.verifierValue, a.pw.hash.Size()) || !blocked(a.keyValue, a.data.keyBits/8) {
		return nil, damagedErr("an encrypted value has the wrong size")
	}
	if a.hmacValue != nil && (len(a.hmacKey)%a.data.blockSize != 0 || len(a.hmacValue)%a.data.blockSize != 0 || len(a.hmacValue) < a.data.hash.Size()) {
		return nil, damagedErr("an integrity value has the wrong size")
	}
	return a, nil
}

// passwordCipher returns the block cipher for one of the three values of a
// password key encryptor, given the iterated hash of the password.
func (a *agile) passwordCipher(hn, blockKey []byte) (cipher.Block, error) {
	return newBlock(a.pw.cipher, fit(digest(a.pw.hash, hn, blockKey), a.pw.keyBits/8))
}

func (a *agile) passwordHash(ctx context.Context, password string) ([]byte, error) {
	return spin(ctx, a.pw.hash, digest(a.pw.hash, a.pw.salt, utf16le(password)), a.spin, true)
}

func (a *agile) passwordIV() []byte { return fit(bytes.Clone(a.pw.salt), a.pw.blockSize) }

func (a *agile) passwordCrypt(hn, blockKey, value []byte, decrypt bool) ([]byte, error) {
	b, err := a.passwordCipher(hn, blockKey)
	if err != nil {
		return nil, err
	}
	out := bytes.Clone(value)
	for len(out)%a.pw.blockSize != 0 {
		out = append(out, 0)
	}
	crypt(b, a.pw.cfb, a.passwordIV(), out, decrypt)
	return out, nil
}

// unlock checks the password and returns the data key (2.3.4.13).
func (a *agile) unlock(ctx context.Context, password string) ([]byte, error) {
	hn, err := a.passwordHash(ctx, password)
	if err != nil {
		return nil, err
	}
	var plain [3][]byte
	for i, v := range [][2][]byte{{blockVerifierInput, a.verifierInput}, {blockVerifierValue, a.verifierValue}, {blockKeyValue, a.keyValue}} {
		if plain[i], err = a.passwordCrypt(hn, v[0], v[1], true); err != nil {
			return nil, err
		}
	}
	want := digest(a.pw.hash, plain[0][:len(a.pw.salt)])
	if subtle.ConstantTimeCompare(want, plain[1][:len(want)]) != 1 {
		return nil, wrongPassword(password)
	}
	return plain[2][:a.data.keyBits/8], nil
}

func (a *agile) iv(blockKey []byte) []byte {
	return fit(digest(a.data.hash, a.data.salt, blockKey), a.data.blockSize)
}

// segments returns the function that encrypts or decrypts one 4096-byte
// segment of the package in place.
func (a *agile) segments(b cipher.Block, decrypt bool) func(int64, []byte) {
	return func(i int64, p []byte) { crypt(b, a.data.cfb, a.iv(le32(uint32(i))), p, decrypt) }
}

// verify checks the HMAC over the whole EncryptedPackage stream (2.3.4.14).
func (a *agile) verify(ctx context.Context, key []byte, stream *io.SectionReader) error {
	b, err := newBlock(a.data.cipher, key)
	if err != nil {
		return err
	}
	hmacKey, want := bytes.Clone(a.hmacKey), bytes.Clone(a.hmacValue)
	crypt(b, a.data.cfb, a.iv(blockHMACKey), hmacKey, true)
	crypt(b, a.data.cfb, a.iv(blockHMACValue), want, true)
	mac := hmac.New(a.data.hash.New, hmacKey[:min(len(hmacKey), a.data.hash.Size())])
	buf := make([]byte, 64<<10)
	for off := int64(0); off < stream.Size(); {
		if err := done(ctx); err != nil {
			return err
		}
		n, err := stream.ReadAt(buf[:min(int64(len(buf)), stream.Size()-off)], off)
		mac.Write(buf[:n])
		off += int64(n)
		if err != nil && (err != io.EOF || n == 0) {
			return err
		}
	}
	if !hmac.Equal(mac.Sum(nil), want[:a.data.hash.Size()]) {
		return errf(diag.ErrEncryption, "integrity-mismatch", "the encrypted package has been damaged or changed")
	}
	return nil
}

// newAgile makes the parameters and keys for a new file. The descriptor is
// complete but for the integrity values, which are zero.
func newAgile(ctx context.Context, c *config, password string) (*agile, []byte, []byte, error) {
	bits, hash, count := c.keyBits, c.hash, c.spin
	if bits == 0 {
		bits = 256
	}
	if hash == 0 {
		hash = crypto.SHA512
	}
	if count == 0 {
		count = 100_000
	}
	switch {
	case bits != 128 && bits != 192 && bits != 256:
		return nil, nil, nil, invalid("an AES key has 128, 192 or 256 bits")
	case hashLabel(hash) == "" || hash == crypto.MD5:
		return nil, nil, nil, invalid("agile encryption is written with SHA-1, SHA-256, SHA-384 or SHA-512")
	case count < 0 || count > agileMaxSpin:
		return nil, nil, nil, invalid("the spin count is outside 0 to 10,000,000")
	}
	rnd, err := c.randomBytes(16 + 16 + 16 + bits/8 + hash.Size())
	if err != nil {
		return nil, nil, nil, err
	}
	take := func(n int) []byte {
		b := rnd[:n:n]
		rnd = rnd[n:]
		return b
	}
	k := keyData{blockSize: 16, keyBits: bits, cipher: "AES", hash: hash, salt: take(16)}
	a := &agile{data: k, pw: k, spin: count}
	a.pw.salt = take(16)
	verifier, key, hmacKey := take(16), take(bits/8), take(hash.Size())
	hn, err := a.passwordHash(ctx, password)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, v := range []struct {
		dst             *[]byte
		blockKey, plain []byte
	}{
		{&a.verifierInput, blockVerifierInput, verifier},
		{&a.verifierValue, blockVerifierValue, digest(hash, verifier)},
		{&a.keyValue, blockKeyValue, key},
	} {
		if *v.dst, err = a.passwordCrypt(hn, v.blockKey, v.plain, false); err != nil {
			return nil, nil, nil, err
		}
	}
	sealed := make([]byte, roundUp(int64(hash.Size()), 16))
	a.hmacKey, a.hmacValue = sealed, sealed
	return a, key, hmacKey, nil
}

// seal stores the integrity values of a new file.
func (a *agile) seal(key, hmacKey, mac []byte) error {
	b, err := newBlock(a.data.cipher, key)
	if err != nil {
		return err
	}
	for _, v := range []struct {
		dst             *[]byte
		blockKey, plain []byte
	}{{&a.hmacKey, blockHMACKey, hmacKey}, {&a.hmacValue, blockHMACValue, mac}} {
		out := make([]byte, roundUp(int64(len(v.plain)), int64(a.data.blockSize)))
		copy(out, v.plain)
		crypt(b, false, a.iv(v.blockKey), out, false)
		*v.dst = out
	}
	return nil
}

func hashLabel(h crypto.Hash) string {
	switch h {
	case crypto.MD5:
		return "MD5"
	case crypto.SHA1:
		return "SHA1"
	case crypto.SHA256:
		return "SHA256"
	case crypto.SHA384:
		return "SHA384"
	case crypto.SHA512:
		return "SHA512"
	}
	return ""
}

// encryptionInfo writes the EncryptionInfo stream. Its length does not depend
// on the values, only on their sizes.
func (a *agile) encryptionInfo() []byte {
	var s strings.Builder
	s.WriteString("\x04\x00\x04\x00\x40\x00\x00\x00")
	s.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\r\n")
	s.WriteString(`<encryption xmlns="` + nsEncryption + `" xmlns:p="` + nsPassword + `">`)
	b64 := base64.StdEncoding.EncodeToString
	params := func(k keyData) {
		s.WriteString(` saltSize="` + strconv.Itoa(len(k.salt)) + `" blockSize="` + strconv.Itoa(k.blockSize) +
			`" keyBits="` + strconv.Itoa(k.keyBits) + `" hashSize="` + strconv.Itoa(k.hash.Size()) +
			`" cipherAlgorithm="` + k.cipher + `" cipherChaining="ChainingModeCBC" hashAlgorithm="` + hashLabel(k.hash) +
			`" saltValue="` + b64(k.salt) + `"`)
	}
	s.WriteString("<keyData")
	params(a.data)
	s.WriteString(`/><dataIntegrity encryptedHmacKey="` + b64(a.hmacKey) + `" encryptedHmacValue="` + b64(a.hmacValue) + `"/>`)
	s.WriteString(`<keyEncryptors><keyEncryptor uri="` + nsPassword + `"><p:encryptedKey spinCount="` + strconv.Itoa(a.spin) + `"`)
	params(a.pw)
	s.WriteString(` encryptedVerifierHashInput="` + b64(a.verifierInput) + `" encryptedVerifierHashValue="` + b64(a.verifierValue) +
		`" encryptedKeyValue="` + b64(a.keyValue) + `"/></keyEncryptor></keyEncryptors></encryption>`)
	return []byte(s.String())
}
