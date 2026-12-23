package officecrypt_test

import (
	"bytes"
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math/rand/v2"
	"testing"

	"recursiveai.org/go/onecrypto/argon2"
	"recursiveai.org/go/onecrypto/legacy"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/officecrypt"
)

// quick keeps the password hashing of tests that write files short.
var quick = officecrypt.WithSpinCount(16)

func pattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i>>9)
	}
	return b
}

func seeded() officecrypt.Option { return officecrypt.WithRandom(rand.NewChaCha8([32]byte{1})) }

func TestRoundTripSizes(t *testing.T) {
	const pw = "pässword 🔑"
	for _, scheme := range []officecrypt.Scheme{officecrypt.Agile, officecrypt.Standard} {
		for _, n := range []int{0, 1, 15, 16, 4080, 4095, 4096, 4097, 8192, 100_001} {
			plain := pattern(n)
			file, err := officecrypt.EncryptBytes(plain, pw, officecrypt.WithScheme(scheme), quick, seeded())
			if err != nil {
				t.Fatal(scheme, n, err)
			}
			again, _ := officecrypt.EncryptBytes(plain, pw, officecrypt.WithScheme(scheme), quick, seeded())
			if !bytes.Equal(file, again) {
				t.Error(scheme, n, "the same randomness gives different bytes")
			}
			p, err := officecrypt.Open(bytes.NewReader(file), int64(len(file)), pw)
			if err != nil {
				t.Fatal(scheme, n, err)
			}
			got, err := io.ReadAll(p)
			if err != nil || !bytes.Equal(got, plain) || p.Size() != int64(n) {
				t.Fatalf("%v %d: %d bytes back, %v", scheme, n, len(got), err)
			}
			r := rand.New(rand.NewPCG(1, uint64(n)))
			for range 50 {
				off := r.IntN(n + 1)
				part := make([]byte, r.IntN(9000))
				m, err := p.ReadAt(part, int64(off))
				want := plain[off:min(n, off+len(part))]
				if !bytes.Equal(part[:m], want) || m < len(part) && err != io.EOF {
					t.Fatalf("%v %d: ReadAt(%d, %d) = %d, %v", scheme, n, len(part), off, m, err)
				}
			}
		}
	}
}

func TestDefaultRandomnessDiffers(t *testing.T) {
	a, _ := officecrypt.EncryptBytes([]byte("PK"), "pw", quick)
	b, _ := officecrypt.EncryptBytes([]byte("PK"), "pw", quick)
	if bytes.Equal(a, b) {
		t.Error("two encryptions share their salts")
	}
}

// offsetOf finds where a stream's bytes start in the compound file.
func offsetOf(t *testing.T, file []byte, name string) int {
	t.Helper()
	data := stream(t, file, name)
	at := bytes.Index(file, data[:min(len(data), 64)])
	if at < 0 {
		t.Fatal("stream not found")
	}
	return at
}

func TestTamperAndTruncation(t *testing.T) {
	plain := pattern(20_000)
	file, err := officecrypt.EncryptBytes(plain, "pw", quick)
	if err != nil {
		t.Fatal(err)
	}
	open := func(b []byte, opts ...officecrypt.Option) error {
		_, err := officecrypt.Decrypt(b, "pw", opts...)
		return err
	}
	flip := func(at int) []byte {
		b := bytes.Clone(file)
		b[at] ^= 1
		return b
	}
	at := offsetOf(t, file, "EncryptedPackage")
	for name, off := range map[string]int{"ciphertext": at + 5000, "declared size": at, "last block": at + 8 + 20_000 - 1} {
		err := open(flip(off))
		// A changed size contradicts the stream, changed ciphertext the check.
		want := diag.ErrEncryption
		if name == "declared size" {
			want = diag.ErrFormat
		}
		if !errors.Is(err, want) || errors.Is(err, diag.ErrPassword) {
			t.Error(name, err)
		}
	}

	// WithDamaged reads it anyway and says so.
	log := diag.NewLog(0)
	got, err := officecrypt.Decrypt(flip(at+5000), "pw", officecrypt.WithDamaged(log))
	if err != nil || len(got) != len(plain) || bytes.Equal(got, plain) {
		t.Fatal("damaged read:", err)
	}
	if d := log.Defects(); len(d) != 1 || d[0].Code != "encryption.integrity-mismatch" {
		t.Error(d)
	}

	for _, n := range []int{300, 512, len(file) / 2, len(file) - 512} {
		if err := open(file[:n]); !errors.Is(err, diag.ErrFormat) {
			t.Errorf("cut to %d: %v", n, err)
		}
	}
	// A whole container whose package stream is cut short.
	short := rebuild(t, file, map[string][]byte{"EncryptedPackage": stream(t, file, "EncryptedPackage")[:4104]})
	if err := open(short); !errors.Is(err, diag.ErrFormat) {
		t.Error("short package:", err)
	}
	if err := open(rebuild(t, file, map[string][]byte{"EncryptedPackage": nil})); !errors.Is(err, diag.ErrFormat) {
		t.Error("empty package:", err)
	}
	if err := open([]byte("PK\x03\x04 a plain package")); !errors.Is(err, officecrypt.ErrNotEncrypted) {
		t.Error("plain:", err)
	}
}

// edit replaces text of the agile descriptor.
func edit(t *testing.T, file []byte, old, new string) []byte {
	t.Helper()
	info := stream(t, file, "EncryptionInfo")
	if !bytes.Contains(info, []byte(old)) {
		t.Fatal("the descriptor lacks " + old)
	}
	return rebuild(t, file, map[string][]byte{"EncryptionInfo": bytes.Replace(info, []byte(old), []byte(new), 1)})
}

func TestDescriptorErrors(t *testing.T) {
	file, err := officecrypt.EncryptBytes(pattern(100), "pw", quick)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		old, new string
		want     error
	}{
		{`cipherAlgorithm="AES"`, `cipherAlgorithm="RC2"`, diag.ErrUnsupported},
		{`hashAlgorithm="SHA512"`, `hashAlgorithm="WHIRLPOOL"`, diag.ErrUnsupported},
		{`ChainingModeCBC`, `ChainingModeGCM`, diag.ErrUnsupported},
		{`keyBits="256"`, `keyBits="257"`, diag.ErrFormat},
		{`blockSize="16"`, `blockSize="32"`, diag.ErrFormat},
		{`hashSize="64"`, `hashSize="20"`, diag.ErrFormat},
		{`saltSize="16"`, `saltSize="15"`, diag.ErrFormat},
		{`saltValue="`, `saltValue="!`, diag.ErrFormat},
		{`encryptedKeyValue="`, `encryptedKeyValue="AAAA`, diag.ErrFormat},
		{`</encryption>`, `</encrypted>`, diag.ErrFormat},
		{`spinCount="16"`, `spinCount="20000000"`, diag.ErrLimit},
	} {
		if _, err := officecrypt.Decrypt(edit(t, file, c.old, c.new), "pw"); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", c.new, err)
		}
	}
	// An unknown version of the encryption information.
	if _, err := officecrypt.Decrypt(edit(t, file, "\x04\x00\x04\x00", "\x05\x00\x05\x00"), "pw"); !errors.Is(err, diag.ErrUnsupported) {
		t.Error(err)
	}
}

func TestExtensibleAndRightsManaged(t *testing.T) {
	header := []byte{3, 0, 3, 0, 0x10, 0, 0, 0, 34, 0, 0, 0, 0x10, 0, 0, 0}
	header = append(header, make([]byte, 28)...)
	header = append(header, 'x', 0)
	for _, c := range "<EncryptionProvider Url=\"http://example.com/\"/>" {
		header = le.AppendUint16(header, uint16(c))
	}
	build := func(items ...cfbio.Item) []byte {
		var b bytes.Buffer
		if err := cfbio.Write(&b, items); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	file := build(cfbio.Bytes("EncryptionInfo", header), cfbio.Bytes("EncryptedPackage", make([]byte, 24)))
	if info := inspect(t, file); info.Scheme != officecrypt.Extensible || info.Provider != "http://example.com/" {
		t.Errorf("%+v", info)
	}
	if _, err := officecrypt.Decrypt(file, "pw"); !errors.Is(err, diag.ErrUnsupported) {
		t.Error(err)
	}
	file = build(cfbio.Bytes("\x06DataSpaces/TransformInfo/DRMEncryptedTransform/\x06Primary", []byte("x")),
		cfbio.Bytes("EncryptedPackage", make([]byte, 24)))
	if info := inspect(t, file); info.Scheme != officecrypt.RightsManaged {
		t.Error(info.Scheme)
	}
	if _, err := officecrypt.Decrypt(file, "pw"); !errors.Is(err, diag.ErrUnsupported) {
		t.Error(err)
	}
}

func TestLimits(t *testing.T) {
	file, err := officecrypt.EncryptBytes(pattern(10_000), "pw", officecrypt.WithSpinCount(1000))
	if err != nil {
		t.Fatal(err)
	}
	limited := func(file []byte, l diag.Limits) string {
		_, err := officecrypt.Decrypt(file, "pw", officecrypt.WithLimits(l))
		var le *diag.LimitError
		if !errors.As(err, &le) {
			return ""
		}
		return le.Limit
	}
	for want, l := range map[string]diag.Limits{
		"MaxSpinCount":     {MaxSpinCount: 999},
		"MaxTotalSize":     {MaxTotalSize: 9999},
		"MaxParts":         {MaxParts: 3},
		"MaxXMLDepth":      {MaxXMLDepth: 2},
		"MaxXMLNameLength": {MaxXMLNameLength: 5},
	} {
		if got := limited(file, l); got != want {
			t.Errorf("limit %q, want %q", got, want)
		}
	}
	huge := rebuild(t, file, map[string][]byte{"EncryptionInfo": make([]byte, 1<<20+1)})
	if got := limited(huge, diag.Limits{}); got != "MaxPartSize" {
		t.Error("long descriptor:", got)
	}

	for want, e := range map[string]officecrypt.ODFEntry{
		"MaxSpinCount": {Iterations: 20_000_000},
		"MaxKDFPasses": {Argon2id: &officecrypt.Argon2Params{Time: 17, Memory: 64, Threads: 1}},
		"MaxKDFMemory": {Argon2id: &officecrypt.Argon2Params{Time: 1, Memory: 1<<20 + 1, Threads: 1}},
	} {
		_, err := e.Decrypt("pw", nil)
		var le *diag.LimitError
		if !errors.As(err, &le) || le.Limit != want {
			t.Error(want, err)
		}
	}
	p := officecrypt.PasswordHash{Algorithm: "SHA-512", Value: make([]byte, 64), SpinCount: 1 << 30}
	if err := p.Verify("pw"); !errors.Is(err, diag.ErrLimit) {
		t.Error("protection spin count:", err)
	}
}

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := officecrypt.EncryptContext(ctx, io.Discard, bytes.NewReader(nil), 0, "pw")
	if !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	file := load(t, "standard.docx")
	if _, err := officecrypt.OpenContext(ctx, bytes.NewReader(file), int64(len(file)), password); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestInvalidArguments(t *testing.T) {
	encrypt := func(pw string, opts ...officecrypt.Option) error {
		return officecrypt.Encrypt(io.Discard, bytes.NewReader(nil), 0, pw, opts...)
	}
	for name, err := range map[string]error{
		"long password": encrypt(string(make([]byte, 256))),
		"key bits":      encrypt("pw", officecrypt.WithKeyBits(100)),
		"hash":          encrypt("pw", officecrypt.WithHash(crypto.MD5)),
		"scheme":        encrypt("pw", officecrypt.WithScheme(officecrypt.XOR)),
	} {
		if !errors.Is(err, diag.ErrInvalid) {
			t.Error(name, err)
		}
	}
	if err := officecrypt.Encrypt(io.Discard, bytes.NewReader([]byte("ab")), 3, "pw", quick); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Error("short source:", err)
	}
	if _, _, err := officecrypt.NewCipher("pw", officecrypt.WithKeyBits(44)); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
}

// Records decrypt the same in any order: the cipher's memory of its place is
// only a shortcut.
func TestRecordOrder(t *testing.T) {
	for _, scheme := range []officecrypt.Scheme{officecrypt.RC4, officecrypt.CryptoAPI} {
		filePass, c, err := officecrypt.NewFilePass("pw", officecrypt.WithScheme(scheme))
		if err != nil {
			t.Fatal(err)
		}
		other, err := officecrypt.ParseFilePass(filePass, "pw")
		if err != nil {
			t.Fatal(err)
		}
		offsets := []int64{100, 1000, 1020, 5000, 30, 1500}
		sealed := map[int64][]byte{}
		for _, off := range offsets {
			sealed[off] = pattern(2000)
			c.EncryptRecord(0x0203, off, sealed[off])
			if bytes.Equal(sealed[off], pattern(2000)) {
				t.Fatal("not encrypted")
			}
		}
		for i := len(offsets) - 1; i >= 0; i-- {
			other.DecryptRecord(0x0203, offsets[i], sealed[offsets[i]])
			if !bytes.Equal(sealed[offsets[i]], pattern(2000)) {
				t.Error(scheme, offsets[i])
			}
		}
		clearRecord := pattern(20)
		c.EncryptRecord(0x0809, 0, clearRecord)
		sheet := pattern(20)
		c.EncryptRecord(0x0085, 40, sheet)
		if !bytes.Equal(clearRecord, pattern(20)) || !bytes.Equal(sheet[:4], pattern(4)) || bytes.Equal(sheet, pattern(20)) {
			t.Error("clear bytes were not left alone")
		}
	}
}

func TestSummaryStream(t *testing.T) {
	c, header, err := officecrypt.NewCipher("pw", officecrypt.WithEncryptedProperties())
	if err != nil {
		t.Fatal(err)
	}
	want := []officecrypt.SummaryStream{
		{Name: "\x05SummaryInformation", Data: pattern(400)},
		{Name: "ObjectPool", Storage: true, Data: pattern(1500)},
	}
	sealed, err := c.EncryptSummary(want)
	if err != nil {
		t.Fatal(err)
	}
	d, err := officecrypt.OpenHeader(header, "pw")
	if err != nil || !d.Info().PropertiesEncrypted {
		t.Fatal(err)
	}
	got, err := d.DecryptSummary(sealed)
	if err != nil || len(got) != 2 {
		t.Fatal(got, err)
	}
	for i, s := range got {
		if s.Name != want[i].Name || s.Storage != want[i].Storage || !bytes.Equal(s.Data, want[i].Data) {
			t.Error("stream", i)
		}
	}
	for _, n := range []int{0, 11, len(sealed) - 1} {
		if _, err := d.DecryptSummary(sealed[:n]); !errors.Is(err, diag.ErrFormat) {
			t.Error(n, err)
		}
	}
}

func TestPasswordHash(t *testing.T) {
	for _, h := range []crypto.Hash{0, crypto.SHA1, crypto.SHA256, crypto.SHA384, crypto.MD5} {
		opts := []officecrypt.Option{quick, officecrypt.WithHash(h)}
		modern, err := officecrypt.NewPasswordHash("pw", opts...)
		if err != nil {
			t.Fatal(err)
		}
		word, err := officecrypt.NewWordPasswordHash("pw", opts...)
		if err != nil {
			t.Fatal(err)
		}
		if modern.Verify("pw") != nil || word.VerifyWord("pw") != nil {
			t.Error(h, "the password does not verify")
		}
		if !errors.Is(modern.Verify("pW"), diag.ErrPassword) || !errors.Is(word.VerifyWord("pW"), diag.ErrPassword) ||
			!errors.Is(word.Verify("pw"), diag.ErrPassword) {
			t.Error(h, "a wrong password verifies")
		}
	}
	if err := (officecrypt.PasswordHash{Algorithm: officecrypt.HashAlgorithmName(2)}).Verify("pw"); !errors.Is(err, diag.ErrUnsupported) {
		t.Error("MD4:", err)
	}
	if officecrypt.HashAlgorithmName(14) != "SHA-512" || officecrypt.HashAlgorithmName(99) != "" {
		t.Error("algorithm identifiers")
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
	plain := pattern(1500)
	sum := sha256.Sum256(plain[:1024])
	salt, iv := pattern(16), pattern(8)
	start := sha1.Sum([]byte("pw"))
	key, _ := pbkdf2.Key(sha1.New, string(start[:]), salt, 10, 16)
	e := officecrypt.ODFEntry{Cipher: officecrypt.ODFBlowfishCFB, Salt: salt, IV: iv, Iterations: 10, ChecksumHash: crypto.SHA256, Checksum: sum[:]}
	for name, mode := range map[string]func(legacy.Cipher, []byte) (cipher.Stream, error){
		"cfb64": legacy.NewCFBDecrypter, "cfb8": legacy.NewCFB8Decrypter,
	} {
		sealed := sealCFB(t, mode, key, iv, plain)
		if got, err := e.Decrypt("pw", sealed); err != nil || !bytes.Equal(got, plain) {
			t.Fatal(name, err)
		}
		if _, err := e.Decrypt("other", sealed); !errors.Is(err, diag.ErrPassword) {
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
	nonce := pattern(12)
	a := officecrypt.ODFEntry{Cipher: officecrypt.ODFAES256GCM, StartKeyHash: crypto.SHA256, Salt: salt,
		Argon2id: &officecrypt.Argon2Params{Time: 2, Memory: 128, Threads: 4}}
	if got, err := a.Decrypt("pw", g.Seal(bytes.Clone(nonce), nonce, plain, nil)); err != nil || !bytes.Equal(got, plain) {
		t.Fatal("argon2id:", err)
	}

	key, _ = pbkdf2.Key(sha1.New, string(start[:]), salt, 10, 32)
	block, _ = aes.NewCipher(key)
	g, _ = cipher.NewGCM(block)
	sealed := g.Seal(bytes.Clone(nonce), nonce, plain, nil)
	e = officecrypt.ODFEntry{Cipher: officecrypt.ODFAES256GCM, Salt: salt, Iterations: 10}
	if got, err := e.Decrypt("pw", sealed); err != nil || !bytes.Equal(got, plain) {
		t.Fatal(err)
	}
	sealed[20] ^= 1
	if _, err = e.Decrypt("pw", sealed); !errors.Is(err, diag.ErrPassword) {
		t.Error("tampered:", err)
	}
}

// A compound file with a damaged header is still opened, and says what was
// wrong with it.
func TestDamagedContainer(t *testing.T) {
	want := pattern(10_000)
	file, err := officecrypt.EncryptBytes(want, "pw", officecrypt.WithSpinCount(1000))
	if err != nil {
		t.Fatal(err)
	}
	open := func(file []byte) *officecrypt.Package {
		p, err := officecrypt.Open(bytes.NewReader(file), int64(len(file)), "pw")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if d := open(file).Defects(); len(d) != 0 {
		t.Error("a sound file:", d)
	}
	file[28] = 0 // the byte order mark ([MS-CFB] 2.2)
	p := open(file)
	if got, err := p.Bytes(); err != nil || !bytes.Equal(got, want) {
		t.Error("content differs:", err)
	}
	if d := p.Defects(); len(d) == 0 || d[0].Code != "packaging.compound-damaged" {
		t.Error("defects:", d)
	}
}

// Both feedback sizes of Blowfish against another implementation: the
// ciphertexts are from libgcrypt 1.12.0, with the key derived from the password
// "pw" as OpenDocument derives it.
func TestODFBlowfishVectors(t *testing.T) {
	const plain = "OpenDocument entries are deflated, then encrypted; 8-bit feedback."
	sum := sha256.Sum256([]byte(plain))
	e := officecrypt.ODFEntry{Cipher: officecrypt.ODFBlowfishCFB, Iterations: 10, ChecksumHash: crypto.SHA256, Checksum: sum[:],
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
		if got, err := e.Decrypt("pw", data); err != nil || string(got) != plain {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}

// readCount counts what is read of a source.
type readCount struct {
	r io.ReaderAt
	n int
}

func (c *readCount) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.n += n
	return n, err
}

// The integrity value precedes the package in the file's directory but is
// computed as the package is written, so the source is read once.
func TestEncryptReadsOnce(t *testing.T) {
	for _, size := range []int{100, 100_000} {
		src := &readCount{r: bytes.NewReader(pattern(size))}
		var out bytes.Buffer
		if err := officecrypt.Encrypt(&out, src, int64(size), "pw", officecrypt.WithSpinCount(1000)); err != nil {
			t.Fatal(err)
		}
		if src.n != size {
			t.Errorf("read %d bytes of %d", src.n, size)
		}
		if got, err := officecrypt.Decrypt(out.Bytes(), "pw"); err != nil || !bytes.Equal(got, pattern(size)) {
			t.Errorf("Decrypt: %v", err)
		}
	}
	// A source shorter than it is said to be fails the whole write.
	err := officecrypt.Encrypt(io.Discard, bytes.NewReader(pattern(10)), 10_000, "pw", officecrypt.WithSpinCount(1000))
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("short source: %v", err)
	}
}

// LibreOffice reads Blowfish with the whole block fed back, not the 8 bits the
// specification names, so that is what is written.
func TestEncryptODFBlowfishFeedback(t *testing.T) {
	plain := []byte("more than one block of eight bytes, and a tail")
	e, sealed, err := officecrypt.EncryptODF("secret", plain,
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
