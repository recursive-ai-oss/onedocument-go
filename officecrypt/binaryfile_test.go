package officecrypt_test

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/officecrypt"
)

func decryptBinary(t testing.TB, file []byte, password string) (*officecrypt.Binary, error) {
	t.Helper()
	return officecrypt.DecryptBinary(bytes.NewReader(file), int64(len(file)), password)
}

func TestDecryptBinary(t *testing.T) {
	for name, want := range map[string]string{"rc4.xls": "on the second sheet", "rc4.doc": "quick brown fox"} {
		file := load(t, name)
		if _, err := decryptBinary(t, file, "wrong"); !errors.Is(err, diag.ErrPassword) {
			t.Error(name, "wrong password:", err)
		}
		b, err := decryptBinary(t, file, password)
		if err != nil {
			t.Fatal(name, err)
		}
		found := false
		for _, s := range b.Streams {
			found = found || contains16(s, want)
		}
		if !found {
			t.Error(name, "does not hold its text")
		}
	}
	for _, name := range []string{"plain.xls", "plain.doc", "plain.ppt", "protected.xlsx"} {
		if _, err := decryptBinary(t, load(t, name), password); !errors.Is(err, officecrypt.ErrNotEncrypted) {
			t.Error(name, err)
		}
	}
}

func TestEncryptXLS(t *testing.T) {
	plain := load(t, "plain.xls")
	size := int64(len(plain))
	book := stream(t, plain, "Workbook")
	for name, scheme := range map[string]officecrypt.Scheme{
		"cryptoapi": officecrypt.CryptoAPI, "rc4": officecrypt.RC4, "xor": officecrypt.XOR,
	} {
		var out bytes.Buffer
		if err := officecrypt.EncryptXLS(&out, bytes.NewReader(plain), size, password, officecrypt.WithScheme(scheme)); err != nil {
			t.Fatal(name, err)
		}
		b, err := decryptBinary(t, out.Bytes(), password)
		if err != nil || b.Info.Scheme != scheme {
			t.Fatal(name, err)
		}
		// Without its FILEPASS record the workbook is the original, but for
		// the positions, which lead to the sheets as before.
		got := b.Streams["Workbook"]
		var types, want []uint16
		records(book, func(r uint16, _ int64, _ []byte) { want = append(want, r) })
		records(got, func(r uint16, _ int64, d []byte) {
			if r != 0x2F {
				types = append(types, r)
			}
			if r == 0x85 {
				if at := le.Uint32(d); le.Uint16(got[at:]) != 0x0809 {
					t.Error(name, "a sheet position does not lead to a BOF")
				}
			}
		})
		if !slices.Equal(types, want) || !bytes.Contains(got, []byte("on the second sheet")) {
			t.Error(name, "the records differ")
		}
		// What is encrypted cannot be encrypted again.
		if err := officecrypt.EncryptXLS(&bytes.Buffer{}, bytes.NewReader(out.Bytes()), int64(out.Len()), password); !errors.Is(err, diag.ErrInvalid) {
			t.Error(name, "encrypted twice:", err)
		}
	}
}

func pptRecord(kind, instance uint16, data []byte) []byte {
	b := le.AppendUint16(le.AppendUint16(nil, instance<<4), kind)
	return append(le.AppendUint32(b, uint32(len(data))), data...)
}

// presentation builds the streams of an encrypted presentation of two
// objects and one picture, in the layout of [MS-PPT] 2.3.
func presentation(t testing.TB) (file []byte, doc, pictures []byte) {
	t.Helper()
	c, header, err := officecrypt.NewCipher(password)
	if err != nil {
		t.Fatal(err)
	}
	objects := [][]byte{pptRecord(0x03E8, 0, pattern(100)), pptRecord(0x03EE, 0, pattern(700))}
	var sealed []byte
	var offsets []uint32
	for i, o := range objects {
		offsets = append(offsets, uint32(len(doc)))
		doc = append(doc, o...)
		s := bytes.Clone(o)
		c.CryptPersist(uint32(i+1), s)
		sealed = append(sealed, s...)
	}
	session := uint32(len(doc))
	dir := le.AppendUint32(nil, 1|3<<20)
	for _, o := range append(offsets, session) {
		dir = le.AppendUint32(dir, o)
	}
	tail := pptRecord(0x2F14, 0, header)
	dirAt := session + uint32(len(tail))
	tail = append(tail, pptRecord(0x1772, 0, dir)...)
	editAt := session + uint32(len(tail))
	edit := make([]byte, 32)
	le.PutUint32(edit[12:], dirAt)
	le.PutUint32(edit[28:], 3)
	tail = append(tail, pptRecord(0x0FF5, 0, edit)...)
	doc, sealed = append(doc, tail...), append(sealed, tail...)

	user := make([]byte, 12)
	le.PutUint32(user[0:], 20)
	le.PutUint32(user[4:], 0xF3D1C4DF)
	le.PutUint32(user[8:], editAt)

	// A JPEG: its header, the identifier, the tag and the data.
	pictures = pptRecord(0xF01D, 0x46A, append(pattern(16), pattern(301)...))
	pic := bytes.Clone(pictures)
	for _, f := range [][]byte{pic[:8], pic[8:24], pic[24:25], pic[25:]} {
		c.CryptPicture(f)
	}
	var out bytes.Buffer
	if err := cfbio.Write(&out, []cfbio.Item{
		cfbio.Bytes("Current User", pptRecord(0x0FF6, 0, user)),
		cfbio.Bytes("PowerPoint Document", sealed),
		cfbio.Bytes("Pictures", pic),
	}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes(), doc, pictures
}

func TestDecryptPresentation(t *testing.T) {
	file, doc, pictures := presentation(t)
	if info := inspect(t, file); info.Scheme != officecrypt.CryptoAPI || info.KeyBits != 128 || info.Major != 4 {
		t.Errorf("%+v", info)
	}
	b, err := decryptBinary(t, file, password)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b.Streams["PowerPoint Document"], doc) || !bytes.Equal(b.Streams["Pictures"], pictures) {
		t.Error("the streams differ")
	}
	if _, err := decryptBinary(t, file, ""); !errors.Is(err, diag.ErrPassword) {
		t.Error("no password:", err)
	}
	// An edit that names itself as its predecessor is refused.
	looped := stream(t, file, "PowerPoint Document")
	at := len(looped) - 40
	le.PutUint32(looped[at+16:], uint32(at))
	if _, err := decryptBinary(t, rebuild(t, file, map[string][]byte{"PowerPoint Document": looped}), password); !errors.Is(err, diag.ErrFormat) {
		t.Error("looping edits:", err)
	}
}

func FuzzDecryptBinary(f *testing.F) {
	file, _, _ := presentation(f)
	f.Add(file)
	for _, name := range []string{"rc4.xls", "rc4.doc", "plain.ppt"} {
		f.Add(load(f, name))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		lim := officecrypt.WithLimits(diag.Limits{MaxPartSize: 1 << 20, MaxParts: 100})
		for _, pw := range []string{password, ""} {
			officecrypt.DecryptBinary(bytes.NewReader(data), int64(len(data)), pw, lim)
		}
		officecrypt.EncryptXLS(&bytes.Buffer{}, bytes.NewReader(data), int64(len(data)), password, lim)
	})
}

// The empty password is a password: it is written as one, and read when none
// is given.
func TestEmptyPassword(t *testing.T) {
	want := pattern(5000)
	for _, scheme := range []officecrypt.Scheme{officecrypt.Agile, officecrypt.Standard} {
		file, err := officecrypt.EncryptBytes(want, "", officecrypt.WithScheme(scheme), officecrypt.WithSpinCount(1000))
		if err != nil {
			t.Fatal(scheme, err)
		}
		if got, err := officecrypt.DecryptBytes(file, ""); err != nil || !bytes.Equal(got, want) {
			t.Error(scheme, err)
		}
		if _, err := officecrypt.DecryptBytes(file, "other"); !errors.Is(err, diag.ErrPassword) {
			t.Error(scheme, "wrong password:", err)
		}
	}
}

func TestBinaryLimits(t *testing.T) {
	file, _, _ := presentation(t)
	for want, lim := range map[string]diag.Limits{"MaxPartSize": {MaxPartSize: 300}, "MaxParts": {MaxParts: 2}} {
		_, err := officecrypt.DecryptBinary(bytes.NewReader(file), int64(len(file)), password, officecrypt.WithLimits(lim))
		var le *diag.LimitError
		if !errors.As(err, &le) || le.Limit != want {
			t.Error(want, err)
		}
	}
}
