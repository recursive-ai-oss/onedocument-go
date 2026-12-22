package officecrypt_test

// Tests against the files in testdata, which LibreOffice and EPPlus wrote (see
// testdata/generate.py).

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"crypto"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/officecrypt"
)

const password = "test-password"

var le = binary.LittleEndian

func load(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func inspect(t testing.TB, b []byte) officecrypt.Info {
	t.Helper()
	info, err := officecrypt.Inspect(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func zipEntry(t testing.TB, pkg []byte, name string) []byte {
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

func TestPackages(t *testing.T) {
	for name, want := range map[string]struct {
		password, part, text string
		scheme               officecrypt.Scheme
	}{
		"standard.docx":               {password, "word/document.xml", "quick brown fox", officecrypt.Standard},
		"standard.xlsx":               {password, "xl/sharedStrings.xml", "on the second sheet", officecrypt.Standard},
		"standard.pptx":               {password, "ppt/slides/slide1.xml", "encrypted presentation", officecrypt.Standard},
		"agile.xlsx":                  {"Epp lus-1", "xl/sharedStrings.xml", "Item 36", officecrypt.Agile},
		"agile-default-password.xlsx": {"", "xl/sharedStrings.xml", "Item 36", officecrypt.Agile},
	} {
		file := load(t, name)
		if info := inspect(t, file); info.Scheme != want.scheme || info.Integrity != (want.scheme == officecrypt.Agile) {
			t.Errorf("%s: %+v", name, info)
		}
		plain, err := officecrypt.Decrypt(file, want.password)
		if err != nil {
			t.Fatal(name, err)
		}
		if !strings.Contains(string(zipEntry(t, plain, want.part)), want.text) {
			t.Error(name, "lacks its text")
		}
		wrong := []string{"Test-password"}
		if want.password != "" {
			wrong = append(wrong, "")
		}
		for _, p := range wrong {
			if _, err := officecrypt.Decrypt(file, p); !errors.Is(err, diag.ErrPassword) {
				t.Errorf("%s with %q: %v", name, p, err)
			}
		}
	}
}

func stream(t testing.TB, file []byte, name string) []byte {
	t.Helper()
	f, err := cfbio.NewReader(bytes.NewReader(file), int64(len(file)), diag.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// records walks a workbook stream.
func records(b []byte, f func(record uint16, offset int64, data []byte)) {
	for off := 0; off+4 <= len(b); {
		record, n := le.Uint16(b[off:]), int(le.Uint16(b[off+2:]))
		if off+4+n > len(b) {
			return
		}
		f(record, int64(off), b[off+4:off+4+n])
		off += 4 + n
	}
}

func TestLibreOfficeWorkbook(t *testing.T) {
	file := load(t, "rc4.xls")
	info := inspect(t, file)
	if info.Scheme != officecrypt.RC4 && info.Scheme != officecrypt.CryptoAPI {
		t.Fatalf("%+v", info)
	}
	t.Logf("rc4.xls: %v, %d bits", info.Scheme, info.KeyBits)
	book := stream(t, file, "Workbook")
	if bytes.Contains(book, []byte("on the second sheet")) {
		t.Fatal("the workbook is not encrypted")
	}
	var cipher officecrypt.RecordCipher
	records(book, func(record uint16, offset int64, data []byte) {
		switch {
		case record == 0x2F:
			if _, err := officecrypt.ParseFilePass(data, "wrong"); !errors.Is(err, diag.ErrPassword) {
				t.Error("wrong password:", err)
			}
			var err error
			if cipher, err = officecrypt.ParseFilePass(data, password); err != nil {
				t.Fatal(err)
			}
		case cipher != nil:
			cipher.DecryptRecord(record, offset, data)
		}
	})
	for _, want := range []string{"row 200", "on the second sheet", "Second"} {
		if !bytes.Contains(book, []byte(want)) {
			t.Error("the decrypted workbook lacks", want)
		}
	}
}

func contains16(b []byte, s string) bool {
	var u []byte
	for _, c := range utf16.Encode([]rune(s)) {
		u = le.AppendUint16(u, c)
	}
	return bytes.Contains(b, u) || bytes.Contains(b, []byte(s))
}

func TestLibreOfficeDocument(t *testing.T) {
	file := load(t, "rc4.doc")
	t.Logf("rc4.doc: %v, %d bits", inspect(t, file).Scheme, inspect(t, file).KeyBits)
	main := stream(t, file, "WordDocument")
	flags, lKey := le.Uint16(main[10:]), le.Uint32(main[14:])
	if flags&0x100 == 0 {
		t.Fatal("not encrypted")
	}
	tableName := "0Table"
	if flags&0x200 != 0 {
		tableName = "1Table"
	}
	table := stream(t, file, tableName)
	c, err := officecrypt.OpenDOC(lKey, flags&0x8000 != 0, table, password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := officecrypt.OpenDOC(lKey, false, table, "wrong"); !errors.Is(err, diag.ErrPassword) {
		t.Error("wrong password:", err)
	}
	if contains16(main, "quick brown fox") {
		t.Fatal("the document is not encrypted")
	}
	// Decrypting in uneven pieces gives the same as all at once.
	for off := 0; off < len(main); off += 777 {
		c.DecryptStream(officecrypt.WordDocumentStream, int64(off), main[off:min(off+777, len(main))])
	}
	if !contains16(main, "quick brown fox") {
		t.Error("the decrypted document lacks its text")
	}
}

func TestPlainFiles(t *testing.T) {
	for _, name := range []string{"plain.doc", "plain.xls", "plain.ppt", "protected.xlsx"} {
		file := load(t, name)
		if info := inspect(t, file); info.Scheme != officecrypt.Unencrypted {
			t.Error(name, info.Scheme)
		}
		if _, err := officecrypt.Decrypt(file, password); !errors.Is(err, officecrypt.ErrNotEncrypted) {
			t.Error(name, err)
		}
	}
	// An encrypted binary file is not a package.
	if _, err := officecrypt.Decrypt(load(t, "rc4.xls"), password); !errors.Is(err, diag.ErrInvalid) || errors.Is(err, officecrypt.ErrNotEncrypted) {
		t.Error(err)
	}
}

// The sheet protection LibreOffice writes uses the 16-bit verifier.
func TestLibreOfficeSheetProtection(t *testing.T) {
	sheet := string(zipEntry(t, load(t, "protected.xlsx"), "xl/worksheets/sheet1.xml"))
	_, rest, ok := strings.Cut(sheet, `password="`)
	if !ok {
		t.Fatal("no password attribute")
	}
	value, _, _ := strings.Cut(rest, `"`)
	if got := strconv.FormatUint(uint64(officecrypt.SpreadsheetPasswordHash(password)), 16); !strings.EqualFold(got, value) {
		t.Errorf("hash %s, LibreOffice wrote %s", got, value)
	}
}

// odfEntries reads the encryption data of an OpenDocument manifest.
func odfEntries(t testing.TB, manifest []byte) map[string]*officecrypt.ODFEntry {
	t.Helper()
	const ns = "urn:oasis:names:tc:opendocument:xmlns:manifest:1.0"
	x := markup.NewReader(bytes.NewReader(manifest))
	out := map[string]*officecrypt.ODFEntry{}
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
			out[path] = &officecrypt.ODFEntry{ChecksumHash: hashOf(attr("checksum-type")), Checksum: decoded("checksum")}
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
			out[path].Argon2id = &officecrypt.Argon2Params{Time: uint32(param("argon2-iterations")),
				Memory: uint32(param("argon2-memory")), Threads: uint8(param("argon2-lanes"))}
		}
	}
}

func TestLibreOfficeODF(t *testing.T) {
	file := load(t, "aes.odt")
	entries := odfEntries(t, zipEntry(t, file, "META-INF/manifest.xml"))
	if len(entries) < 4 {
		t.Fatal("entries:", len(entries))
	}
	for path, e := range entries {
		data := zipEntry(t, file, path)
		if _, err := e.Decrypt("wrong", data); !errors.Is(err, diag.ErrPassword) {
			t.Error(path, "wrong password:", err)
		}
		plain, err := e.Decrypt(password, data)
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
	file := load(t, "argon2.odt")
	e := odfEntries(t, zipEntry(t, file, "META-INF/manifest.xml"))["encrypted-package"]
	if e == nil || e.Argon2id == nil {
		t.Fatal("no Argon2id entry")
	}
	if a := *e.Argon2id; a != (officecrypt.Argon2Params{Time: 3, Memory: 1 << 16, Threads: 4}) {
		t.Errorf("parameters %+v", a)
	}
	data := zipEntry(t, file, "encrypted-package")
	if _, err := e.Decrypt("wrong", data); !errors.Is(err, diag.ErrPassword) {
		t.Error("wrong password:", err)
	}
	plain, err := e.Decrypt(password, data)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := io.ReadAll(flate.NewReader(bytes.NewReader(plain)))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(zipEntry(t, pkg, "content.xml"), []byte("quick brown fox")) {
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
	_, err := odfEntries(t, []byte(manifest))["content.xml"].Decrypt("pw", make([]byte, 64))
	var le *diag.LimitError
	if !errors.As(err, &le) || le.Limit != "MaxKDFWork" || le.Max != 1<<23 {
		t.Error(err)
	}
}
