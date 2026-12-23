package odf

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onecrypto/argon2"
	"recursiveai.org/go/onecrypto/legacy"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/officecrypt"
)

// The files are those package officecrypt is tested with.
const entryPassword = "test-password"

func entryFixture(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../officecrypt/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func entryZip(t testing.TB, pkg []byte, name string) []byte {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(pkg), int64(len(pkg)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := z.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func entryPattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i>>9)
	}
	return b
}

// odfEntries reads the encryption data of an OpenDocument manifest.
func odfEntries(t testing.TB, manifest []byte) map[string]*cryptEntry {
	t.Helper()
	const ns = "urn:oasis:names:tc:opendocument:xmlns:manifest:1.0"
	x := markup.NewReader(bytes.NewReader(manifest))
	out := map[string]*cryptEntry{}
	var path string
	attr := func(name string) string {
		v, _ := x.Attr(ns, name)
		return string(v)
	}
	decoded := func(name string) []byte {
		b, err := base64.StdEncoding.DecodeString(attr(name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	hashOf := func(uri string) crypto.Hash {
		if strings.Contains(uri, "sha256") {
			return crypto.SHA256
		}
		return crypto.SHA1
	}
	for {
		ev, err := x.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if ev != markup.StartElement {
			continue
		}
		switch {
		case x.Is(ns, "file-entry"):
			path = attr("full-path")
		case x.Is(ns, "encryption-data"):
			out[path] = &cryptEntry{ChecksumHash: hashOf(attr("checksum-type")), Checksum: decoded("checksum")}
		case x.Is(ns, "algorithm"):
			switch name := attr("algorithm-name"); {
			case strings.HasSuffix(name, "aes256-cbc"):
				out[path].Cipher = officecrypt.ODFAES256CBC
			case strings.HasSuffix(name, "aes256-gcm"):
				out[path].Cipher = officecrypt.ODFAES256GCM
			default:
				t.Fatal("cipher", name)
			}
			out[path].IV = decoded("initialisation-vector")
		case x.Is(ns, "start-key-generation"):
			out[path].StartKeyHash = hashOf(attr("start-key-generation-name"))
		case x.Is(ns, "key-derivation"):
			out[path].Salt = decoded("salt")
			if !strings.HasSuffix(attr("key-derivation-name"), "argon2id") {
				out[path].Iterations, _ = strconv.Atoi(attr("iteration-count"))
				continue
			}
			param := func(name string) uint64 {
				v, _ := x.Attr("urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0", name)
				n, err := strconv.ParseUint(string(v), 10, 32)
				if err != nil {
					t.Fatal(name, err)
				}
				return n
			}
			out[path].Argon2id = &argon2Params{Time: uint32(param("argon2-iterations")),
				Memory: uint32(param("argon2-memory")), Threads: uint8(param("argon2-lanes"))}
		}
	}
}

func TestLibreOfficeODF(t *testing.T) {
	file := entryFixture(t, "aes.odt")
	entries := odfEntries(t, entryZip(t, file, "META-INF/manifest.xml"))
	if len(entries) < 4 {
		t.Fatal("entries:", len(entries))
	}
	for path, e := range entries {
		data := entryZip(t, file, path)
		if _, err := e.decrypt("wrong", data, diag.Limits{}); !errors.Is(err, diag.ErrPassword) {
			t.Error(path, "wrong password:", err)
		}
		plain, err := e.decrypt(entryPassword, data, diag.Limits{})
		if err != nil {
			t.Fatal(path, err)
		}
		inflated, err := io.ReadAll(flate.NewReader(bytes.NewReader(plain)))
		if err != nil {
			t.Fatal(path, err)
		}
		if path == "content.xml" && !bytes.Contains(inflated, []byte("quick brown fox")) {
			t.Error("content.xml lacks its text")
		}
	}
}

// The newest ODF that LibreOffice writes: Argon2id and AES-GCM over the whole
// package, held in one entry.
func TestLibreOfficeArgon2(t *testing.T) {
	file := entryFixture(t, "argon2.odt")
	e := odfEntries(t, entryZip(t, file, "META-INF/manifest.xml"))["encrypted-package"]
	if e == nil || e.Argon2id == nil {
		t.Fatal("no Argon2id entry")
	}
	if a := *e.Argon2id; a != (argon2Params{Time: 3, Memory: 1 << 16, Threads: 4}) {
		t.Errorf("parameters %+v", a)
	}
	data := entryZip(t, file, "encrypted-package")
	if _, err := e.decrypt("wrong", data, diag.Limits{}); !errors.Is(err, diag.ErrPassword) {
		t.Error("wrong password:", err)
	}
	plain, err := e.decrypt(entryPassword, data, diag.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := io.ReadAll(flate.NewReader(bytes.NewReader(plain)))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(entryZip(t, pkg, "content.xml"), []byte("quick brown fox")) {
		t.Error("the decrypted package lacks its text")
	}
}

// A manifest whose passes and memory are each within bounds asks for too much
// work together, and is refused before anything is derived.
func TestODFWorkBound(t *testing.T) {
	manifest := `<manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0" xmlns:loext="urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0">
<manifest:file-entry manifest:full-path="content.xml"><manifest:encryption-data>
<manifest:algorithm manifest:algorithm-name="http://www.w3.org/2009/xmlenc11#aes256-gcm" manifest:initialisation-vector="AAAAAAAAAAAAAAAA"/>
<manifest:key-derivation manifest:key-derivation-name="urn:org:documentfoundation:names:experimental:office:manifest:argon2id" loext:argon2-iterations="9" loext:argon2-memory="1048576" loext:argon2-lanes="4" manifest:salt="AAAAAAAAAAAAAAAAAAAAAA=="/>
</manifest:encryption-data></manifest:file-entry></manifest:manifest>`
	_, err := odfEntries(t, []byte(manifest))["content.xml"].decrypt("pw", make([]byte, 64), diag.Limits{})
	var le *diag.LimitError
	if !errors.As(err, &le) || le.Limit != "MaxKDFWork" || le.Max != 1<<23 {
		t.Error(err)
	}
}

// A manifest cannot ask for more work than the limits allow.
func TestEntryLimits(t *testing.T) {
	for want, e := range map[string]cryptEntry{
		"MaxSpinCount": {Iterations: 20_000_000},
		"MaxKDFPasses": {Argon2id: &argon2Params{Time: 17, Memory: 64, Threads: 1}},
		"MaxKDFMemory": {Argon2id: &argon2Params{Time: 1, Memory: 1<<20 + 1, Threads: 1}},
	} {
		_, err := e.decrypt("pw", nil, diag.Limits{})
		var le *diag.LimitError
		if !errors.As(err, &le) || le.Limit != want {
			t.Error(want, err)
		}
	}
}

// sealCFB encrypts with a cipher that only has decrypters: each byte of the key
// stream is read by decrypting the ciphertext so far and one zero.
func sealCFB(t *testing.T, mode func(legacy.Cipher, []byte) (cipher.Stream, error), key, iv, plain []byte) []byte {
	b, err := legacy.NewBlowfish(key)
	if err != nil {
		t.Fatal(err)
	}
	sealed := make([]byte, 0, len(plain))
	for _, p := range plain {
		s, err := mode(b, iv)
		if err != nil {
			t.Fatal(err)
		}
		buf := append(bytes.Clone(sealed), 0)
		s.XORKeyStream(buf, buf)
		sealed = append(sealed, p^buf[len(buf)-1])
	}
	return sealed
}

// Both feedback sizes of Blowfish are read, with either derivation, and AES-GCM.
func TestODFModes(t *testing.T) {
	plain := entryPattern(1500)
	sum := sha256.Sum256(plain[:1024])
	salt, iv := entryPattern(16), entryPattern(8)
	start := sha1.Sum([]byte("pw"))
	key, _ := pbkdf2.Key(sha1.New, string(start[:]), salt, 10, 16)
	e := cryptEntry{Cipher: officecrypt.ODFBlowfishCFB, Salt: salt, IV: iv, Iterations: 10, ChecksumHash: crypto.SHA256, Checksum: sum[:]}
	for name, mode := range map[string]func(legacy.Cipher, []byte) (cipher.Stream, error){
		"cfb64": legacy.NewCFBDecrypter, "cfb8": legacy.NewCFB8Decrypter,
	} {
		sealed := sealCFB(t, mode, key, iv, plain)
		if got, err := e.decrypt("pw", sealed, diag.Limits{}); err != nil || !bytes.Equal(got, plain) {
			t.Fatal(name, err)
		}
		if _, err := e.decrypt("other", sealed, diag.Limits{}); !errors.Is(err, diag.ErrPassword) {
			t.Error(name, "wrong password:", err)
		}
	}

	// Argon2id, with the parameters in the order of the manifest.
	start256 := sha256.Sum256([]byte("pw"))
	key, err := argon2.Key(start256[:], salt, argon2.Params{Passes: 2, Memory: 128, Lanes: 4}, 32)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := aes.NewCipher(key)
	g, _ := cipher.NewGCM(block)
	nonce := entryPattern(12)
	a := cryptEntry{Cipher: officecrypt.ODFAES256GCM, StartKeyHash: crypto.SHA256, Salt: salt,
		Argon2id: &argon2Params{Time: 2, Memory: 128, Threads: 4}}
	if got, err := a.decrypt("pw", g.Seal(bytes.Clone(nonce), nonce, plain, nil), diag.Limits{}); err != nil || !bytes.Equal(got, plain) {
		t.Fatal("argon2id:", err)
	}

	key, _ = pbkdf2.Key(sha1.New, string(start[:]), salt, 10, 32)
	block, _ = aes.NewCipher(key)
	g, _ = cipher.NewGCM(block)
	sealed := g.Seal(bytes.Clone(nonce), nonce, plain, nil)
	e = cryptEntry{Cipher: officecrypt.ODFAES256GCM, Salt: salt, Iterations: 10}
	if got, err := e.decrypt("pw", sealed, diag.Limits{}); err != nil || !bytes.Equal(got, plain) {
		t.Fatal(err)
	}
	sealed[20] ^= 1
	if _, err = e.decrypt("pw", sealed, diag.Limits{}); !errors.Is(err, diag.ErrPassword) {
		t.Error("tampered:", err)
	}
}

// Both feedback sizes of Blowfish against another implementation: the
// ciphertexts are from libgcrypt 1.12.0, with the key derived from the password
// "pw" as OpenDocument derives it.
func TestODFBlowfishVectors(t *testing.T) {
	const plain = "OpenDocument entries are deflated, then encrypted; 8-bit feedback."
	sum := sha256.Sum256([]byte(plain))
	e := cryptEntry{Cipher: officecrypt.ODFBlowfishCFB, Iterations: 10, ChecksumHash: crypto.SHA256, Checksum: sum[:],
		Salt: []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
		IV:   []byte{0xa0, 0xa1, 0xa2, 0xa3, 0xa4, 0xa5, 0xa6, 0xa7}}
	for name, sealed := range map[string]string{
		"cfb64": "79d255c7a5734076e729ce1657566757f1bdb36a914b031d8026a7a3a93ffd323b4e553a922adf448e3893be4424b9d9fae80f32a9e92e331a02798d75549ddcae20",
		"cfb8":  "7919931a816523b07b8805d3cf69c46b7fedfd42ba4b0370d071434dc1489120fbe15d569ea78614ee9c7ba948042111c9d4cf1a2b6356f55b4256c8aba5f822854b",
	} {
		data, err := hex.DecodeString(sealed)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := e.decrypt("pw", data, diag.Limits{}); err != nil || string(got) != plain {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}

// LibreOffice reads Blowfish with the whole block fed back, not the 8 bits the
// specification names, so that is what is written.
func TestEncryptODFBlowfishFeedback(t *testing.T) {
	plain := []byte("more than one block of eight bytes, and a tail")
	e, sealed, err := encryptEntry("secret", plain,
		officecrypt.WithODFCipher(officecrypt.ODFBlowfishCFB), officecrypt.WithSpinCount(1000))
	if err != nil {
		t.Fatal(err)
	}
	start := sha1.Sum([]byte("secret"))
	key, err := pbkdf2.Key(sha1.New, string(start[:]), e.Salt, 1000, 16)
	if err != nil {
		t.Fatal(err)
	}
	b, err := legacy.NewBlowfish(key)
	if err != nil {
		t.Fatal(err)
	}
	s, err := legacy.NewCFBDecrypter(b, e.IV)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(sealed))
	s.XORKeyStream(got, sealed)
	if !bytes.Equal(got, plain) {
		t.Errorf("got %q", got)
	}
}
