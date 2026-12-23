package officecrypt_test

// Writes encrypted files of every kind the package can write, reads each one
// back, and, when OFFICECRYPT_OUT names a directory, leaves them there for
// testdata/verify.py to open with LibreOffice.

import (
	"bytes"
	"crypto"
	"os"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/officecrypt"
)

func keep(t *testing.T, name string, file []byte) {
	t.Helper()
	if dir := os.Getenv("OFFICECRYPT_OUT"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, name), file, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWritePackages(t *testing.T) {
	for _, kind := range []string{"docx", "xlsx", "pptx"} {
		plain, err := officecrypt.DecryptBytes(load(t, "standard."+kind), password)
		if err != nil {
			t.Fatal(err)
		}
		for name, opts := range map[string][]officecrypt.Option{
			"agile":           nil,
			"agile128-sha1":   {officecrypt.WithKeyBits(128), officecrypt.WithHash(crypto.SHA1)},
			"agile192-sha384": {officecrypt.WithKeyBits(192), officecrypt.WithHash(crypto.SHA384), officecrypt.WithSpinCount(1000)},
			"standard":        {officecrypt.WithScheme(officecrypt.Standard)},
			"standard256":     {officecrypt.WithScheme(officecrypt.Standard), officecrypt.WithKeyBits(256)},
		} {
			file, err := officecrypt.EncryptBytes(plain, password, opts...)
			if err != nil {
				t.Fatal(name, err)
			}
			back, err := officecrypt.DecryptBytes(file, password)
			if err != nil || !bytes.Equal(back, plain) {
				t.Fatal(name, "does not come back", err)
			}
			// LibreOffice reads standard encryption with 128-bit keys only.
			if name != "standard256" {
				keep(t, name+"."+kind, file)
			}
		}
	}
}

func cfb(t *testing.T, file []byte) *cfbio.Reader {
	t.Helper()
	f, err := cfbio.NewReader(bytes.NewReader(file), int64(len(file)), diag.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// rebuild writes a compound file again with some streams replaced.
func rebuild(t *testing.T, file []byte, replace map[string][]byte) []byte {
	t.Helper()
	f, err := cfbio.NewReader(bytes.NewReader(file), int64(len(file)), diag.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	var items []cfbio.Item
	done := map[string]bool{}
	var walk func(string)
	walk = func(dir string) {
		for _, e := range f.List(dir) {
			path := e.Name
			if dir != "" {
				path = dir + "/" + e.Name
			}
			if e.Storage {
				items = append(items, cfbio.Item{Path: path, Storage: true, CLSID: e.CLSID})
				walk(path)
				continue
			}
			data, ok := replace[path]
			if !ok {
				if data, err = f.ReadFile(path); err != nil {
					t.Fatal(err)
				}
			}
			done[path] = true
			items = append(items, cfbio.Bytes(path, data))
		}
	}
	walk("")
	for path, data := range replace {
		if !done[path] {
			items = append(items, cfbio.Bytes(path, data))
		}
	}
	var out bytes.Buffer
	if err := cfbio.Write(&out, items); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// encryptWorkbook puts a FILEPASS record after the first BOF of a plain
// workbook stream, moves the sheet positions by its length and encrypts.
func encryptWorkbook(t *testing.T, book, filePass []byte, c officecrypt.RecordCipher) []byte {
	t.Helper()
	shift := 4 + len(filePass)
	var out []byte
	records(book, func(record uint16, offset int64, data []byte) {
		data = bytes.Clone(data)
		if record == 0x85 {
			le.PutUint32(data, le.Uint32(data)+uint32(shift))
		}
		at := int64(len(out))
		c.EncryptRecord(record, at, data)
		out = le.AppendUint16(le.AppendUint16(out, record), uint16(len(data)))
		out = append(out, data...)
		if offset == 0 {
			out = le.AppendUint16(le.AppendUint16(out, 0x2F), uint16(len(filePass)))
			out = append(out, filePass...)
		}
	})
	return out
}

func TestWriteWorkbooks(t *testing.T) {
	plain := load(t, "plain.xls")
	book := stream(t, plain, "Workbook")
	for name, opts := range map[string][]officecrypt.Option{
		"cryptoapi":   nil,
		"cryptoapi40": {officecrypt.WithKeyBits(40)},
		"rc4":         {officecrypt.WithScheme(officecrypt.RC4)},
		"xor":         {officecrypt.WithScheme(officecrypt.XOR)},
	} {
		filePass, c, err := officecrypt.NewFilePass(password, opts...)
		if err != nil {
			t.Fatal(err)
		}
		file := rebuild(t, plain, map[string][]byte{"Workbook": encryptWorkbook(t, book, filePass, c)})
		if inspect(t, file).Scheme != c.Info().Scheme {
			t.Error(name, inspect(t, file))
		}
		// LibreOffice reads CryptoAPI with 128-bit keys only.
		if name != "cryptoapi40" {
			keep(t, name+".xls", file)
		}

		// Reading it back gives the records of the original.
		var read officecrypt.RecordCipher
		var texts bytes.Buffer
		records(stream(t, file, "Workbook"), func(record uint16, offset int64, data []byte) {
			switch {
			case record == 0x2F:
				if read, err = officecrypt.ParseFilePass(data, password); err != nil {
					t.Fatal(name, err)
				}
			case read != nil:
				read.DecryptRecord(record, offset, data)
				texts.Write(data)
			}
		})
		if !bytes.Contains(texts.Bytes(), []byte("on the second sheet")) {
			t.Error(name, "does not come back")
		}
	}
}

func fib(t *testing.T, doc []byte) (main []byte, tableName string) {
	main = stream(t, doc, "WordDocument")
	if le.Uint16(main[10:])&0x200 != 0 {
		return main, "1Table"
	}
	return main, "0Table"
}

func TestWriteDocuments(t *testing.T) {
	// RC4: LibreOffice's encrypted file has a header of the same length, so
	// its streams can be encrypted again without moving anything.
	source := load(t, "rc4.doc")
	main, tableName := fib(t, source)
	table := stream(t, source, tableName)
	old, err := officecrypt.OpenDOC(le.Uint32(main[14:]), false, table, password)
	if err != nil {
		t.Fatal(err)
	}
	lKey, header, c, err := officecrypt.NewDOC("second-secret", officecrypt.WithScheme(officecrypt.RC4))
	if err != nil || lKey != le.Uint32(main[14:]) {
		t.Fatal(lKey, err)
	}
	old.DecryptStream(officecrypt.WordDocumentStream, 0, main)
	c.EncryptStream(officecrypt.WordDocumentStream, 0, main)
	old.DecryptStream(officecrypt.TableStream, 0, table)
	c.EncryptStream(officecrypt.TableStream, 0, table)
	copy(table, header)
	replace := map[string][]byte{"WordDocument": main, tableName: table}
	if _, err := cfb(t, source).Open("Data"); err == nil {
		data := stream(t, source, "Data")
		old.DecryptStream(officecrypt.DataStream, 0, data)
		c.EncryptStream(officecrypt.DataStream, 0, data)
		replace["Data"] = data
	}
	keep(t, "rc4-password2.doc", rebuild(t, source, replace))

	// XOR obfuscation needs no header, so a plain file can be obfuscated.
	source = load(t, "plain.doc")
	main, tableName = fib(t, source)
	table = stream(t, source, tableName)
	key, _, x, err := officecrypt.NewDOC(password, officecrypt.WithScheme(officecrypt.XOR))
	if err != nil {
		t.Fatal(err)
	}
	le.PutUint16(main[10:], le.Uint16(main[10:])|0x8100)
	le.PutUint32(main[14:], key)
	want := bytes.Clone(table)
	x.EncryptStream(officecrypt.WordDocumentStream, 0, main)
	x.EncryptStream(officecrypt.TableStream, 0, table)
	replace = map[string][]byte{"WordDocument": main, tableName: table}
	file := rebuild(t, source, replace)
	keep(t, "xor.doc", file)
	y, err := officecrypt.OpenDOC(key, true, nil, password)
	if err != nil {
		t.Fatal(err)
	}
	got := stream(t, file, tableName)
	y.DecryptStream(officecrypt.TableStream, 0, got)
	if !bytes.Equal(got, want) {
		t.Error("the obfuscated table does not come back")
	}
}

// encryptPresentation encrypts the persist objects of a plain presentation
// with one edit, and appends the CryptSession10Container, a persist directory
// and a user edit that name it.
func encryptPresentation(t *testing.T, doc, user, header []byte, c *officecrypt.Cipher) ([]byte, []byte) {
	t.Helper()
	doc, user = bytes.Clone(doc), bytes.Clone(user)
	edit := le.Uint32(user[16:])
	atom := bytes.Clone(doc[edit : edit+8+le.Uint32(doc[edit+4:])])
	if le.Uint32(atom[16:]) != 0 {
		t.Fatal("the presentation has more than one edit")
	}
	dirAt := le.Uint32(atom[20:])
	entries := doc[dirAt+8 : dirAt+8+le.Uint32(doc[dirAt+4:])]
	offsets := map[uint32]uint32{}
	var last uint32
	for len(entries) >= 4 {
		first, n := le.Uint32(entries)&0xFFFFF, le.Uint32(entries)>>20
		entries = entries[4:]
		for i := range n {
			offsets[first+i] = le.Uint32(entries)
			last = max(last, first+i)
			entries = entries[4:]
		}
	}
	for id, at := range offsets {
		c.CryptPersist(id, doc[at:at+8+le.Uint32(doc[at+4:])])
	}
	session := last + 1
	out := bytes.Clone(doc[:dirAt])
	offsets[session] = uint32(len(out))
	out = le.AppendUint16(le.AppendUint16(out, 0x000F), 0x2F14) // RT_CryptSession10Container
	out = append(le.AppendUint32(out, uint32(len(header))), header...)
	newDir := uint32(len(out))
	out = le.AppendUint16(le.AppendUint16(out, 0), 0x1772) // RT_PersistDirectoryAtom
	out = le.AppendUint32(out, 4+4*session)
	out = le.AppendUint32(out, 1|session<<20)
	for id := uint32(1); id <= session; id++ {
		out = le.AppendUint32(out, offsets[id])
	}
	atom = append(atom[:36], le.AppendUint32(nil, session)...)
	le.PutUint32(atom[4:], 32)
	le.PutUint32(atom[20:], newDir)
	le.PutUint32(atom[28:], session)
	le.PutUint32(user[12:], 0xF3D1C4DF)
	le.PutUint32(user[16:], uint32(len(out)))
	return append(out, atom...), user
}

func TestWritePresentations(t *testing.T) {
	plain := load(t, "plain.ppt")
	doc, user := stream(t, plain, "PowerPoint Document"), stream(t, plain, "Current User")
	for _, bits := range []int{128, 40} {
		c, header, err := officecrypt.NewCipher(password, officecrypt.WithKeyBits(bits))
		if err != nil {
			t.Fatal(err)
		}
		newDoc, newUser := encryptPresentation(t, doc, user, header, c)
		file := rebuild(t, plain, map[string][]byte{"PowerPoint Document": newDoc, "Current User": newUser})
		if inspect(t, file).Scheme != officecrypt.CryptoAPI {
			t.Error(inspect(t, file))
		}
	}
}
