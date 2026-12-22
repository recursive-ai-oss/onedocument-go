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
	"errors"
	"io"
	"math/rand/v2"
	"testing"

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
		if !errors.Is(err, diag.ErrEncryption) || errors.Is(err, diag.ErrPassword) {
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
	if err := open(short); !errors.Is(err, diag.ErrEncryption) {
		t.Error("short package:", err)
	}
	if err := open(rebuild(t, file, map[string][]byte{"EncryptedPackage": nil})); !errors.Is(err, diag.ErrEncryption) {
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
		{`keyBits="256"`, `keyBits="257"`, diag.ErrEncryption},
		{`blockSize="16"`, `blockSize="32"`, diag.ErrEncryption},
		{`hashSize="64"`, `hashSize="20"`, diag.ErrEncryption},
		{`saltSize="16"`, `saltSize="15"`, diag.ErrEncryption},
		{`saltValue="`, `saltValue="!`, diag.ErrEncryption},
		{`encryptedKeyValue="`, `encryptedKeyValue="AAAA`, diag.ErrEncryption},
		{`</encryption>`, `</encrypted>`, diag.ErrEncryption},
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
		"no password":   encrypt(""),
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
		if _, err := d.DecryptSummary(sealed[:n]); !errors.Is(err, diag.ErrEncryption) {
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

// The two modes of Blowfish, with a stand-in for the cipher, and AES-GCM.
func TestODFModes(t *testing.T) {
	plain := pattern(3000)
	sum := sha256.Sum256(plain[:1024])
	salt, iv := pattern(16), pattern(16)
	start := sha1.Sum([]byte("pw"))
	key, _ := pbkdf2.Key(sha1.New, string(start[:]), salt, 10, 16)
	block, _ := aes.NewCipher(key)
	standIn := officecrypt.ODFAlgorithms{Blowfish: func(key, iv []byte, cfb8, decrypt bool) (cipher.Stream, error) {
		b, err := aes.NewCipher(key)
		if !cfb8 {
			iv = make([]byte, 16) // any other key stream
		}
		return cipher.NewCTR(b, iv), err
	}}
	e := officecrypt.ODFEntry{Cipher: officecrypt.ODFBlowfishCFB, Salt: salt, IV: iv, Iterations: 10, ChecksumHash: crypto.SHA256, Checksum: sum[:]}
	// Only the second mode tried gives the checksum.
	sealed := make([]byte, len(plain))
	cipher.NewCTR(block, iv).XORKeyStream(sealed, plain)
	got, err := e.Decrypt("pw", sealed, officecrypt.WithODFAlgorithms(standIn))
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatal(err)
	}
	if _, err := e.Decrypt("pw", sealed); !errors.Is(err, diag.ErrUnsupported) {
		t.Error("without Blowfish:", err)
	}

	key, _ = pbkdf2.Key(sha1.New, string(start[:]), salt, 10, 32)
	block, _ = aes.NewCipher(key)
	g, _ := cipher.NewGCM(block)
	nonce := pattern(12)
	sealed = g.Seal(bytes.Clone(nonce), nonce, plain, nil)
	e = officecrypt.ODFEntry{Cipher: officecrypt.ODFAES256GCM, Salt: salt, Iterations: 10}
	if got, err = e.Decrypt("pw", sealed); err != nil || !bytes.Equal(got, plain) {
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
