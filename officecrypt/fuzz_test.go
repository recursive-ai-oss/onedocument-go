package officecrypt

import (
	"bytes"
	"os"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
)

func seedStream(f *testing.F, file, name string) []byte {
	b, err := os.ReadFile("testdata/" + file)
	if err != nil {
		f.Fatal(err)
	}
	r, err := cfbio.NewReader(bytes.NewReader(b), int64(len(b)), diag.Limits{})
	if err != nil {
		f.Fatal(err)
	}
	s, err := r.ReadFile(name)
	if err != nil {
		f.Fatal(err)
	}
	return s
}

// The EncryptionInfo stream of a package, in all three layouts.
func FuzzEncryptionInfo(f *testing.F) {
	f.Add(seedStream(f, "agile.xlsx", "EncryptionInfo"))
	f.Add(seedStream(f, "standard.docx", "EncryptionInfo"))
	f.Add([]byte{3, 0, 3, 0, 0x10, 0, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		c := newConfig([]Option{WithLimits(diag.Limits{MaxSpinCount: 100_000})})
		if e, err := parseInfo(data, &c); err == nil {
			e.info()
		}
	})
}

// The encryption headers of binary files: the data of FILEPASS, the start of
// a Table stream and the CryptSession10Container.
func FuzzBinaryHeader(f *testing.F) {
	for _, scheme := range []Scheme{RC4, CryptoAPI, XOR} {
		b, _, err := NewFilePass("pw", WithScheme(scheme))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if c, err := ParseFilePass(data, "pw"); err == nil {
			c.DecryptRecord(0x203, 5000, make([]byte, 40))
		}
		if c, err := OpenDOC(uint32(len(data)), false, data, "pw"); err == nil {
			c.DecryptStream(TableStream, 0, make([]byte, 600))
		}
	})
}

func FuzzSummary(f *testing.F) {
	c, _, err := NewCipher("pw")
	if err != nil {
		f.Fatal(err)
	}
	seed, err := c.EncryptSummary([]SummaryStream{{Name: "a", Data: []byte("bc")}})
	if err != nil {
		f.Fatal(err)
	}
	// The two leading fields are decrypted before they are read, so the
	// fuzzer's input has them in the clear.
	flip := func(b []byte) []byte {
		b = bytes.Clone(b)
		if len(b) >= 8 {
			c.crypt(0, b[:8])
		}
		return b
	}
	f.Add(flip(seed))
	f.Fuzz(func(t *testing.T, data []byte) { c.DecryptSummary(flip(data)) })
}

// A whole file.
func FuzzOpen(f *testing.F) {
	for _, scheme := range []Scheme{Agile, Standard} {
		b, err := EncryptBytes([]byte("PK content"), "pw", WithScheme(scheme), WithSpinCount(1))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	lim := WithLimits(diag.Limits{MaxSpinCount: 100, MaxTotalSize: 1 << 20, MaxParts: 100})
	f.Fuzz(func(t *testing.T, data []byte) {
		Inspect(bytes.NewReader(data), int64(len(data)), lim)
		if p, err := Open(bytes.NewReader(data), int64(len(data)), "pw", lim); err == nil {
			p.Bytes()
		}
	})
}
