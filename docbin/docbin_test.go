package docbin_test

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docbin"
	"recursiveai.org/go/onedocument/document"
)

// saved converts a file and reads back what was written.
func saved(t *testing.T, b []byte, opts ...docbin.Option) (*document.Document, *diag.LossReport) {
	t.Helper()
	d, loss, err := docbin.ReadBytes(b, opts...)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if _, err := d.Package().WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	back, err := document.OpenBytes([]byte(out.String()))
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Defects()) != 0 {
		t.Errorf("the written document has defects: %v", back.Defects())
	}
	return d, loss
}

func documentXML(t *testing.T, d *document.Document) string {
	t.Helper()
	data, err := d.Package().MainPart().Data()
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestConvert(t *testing.T) {
	d, loss := saved(t, sample().bytes())
	if !loss.Lossless() || len(d.Defects()) != 0 {
		t.Errorf("loss %v, defects %v", loss.Losses(), d.Defects())
	}
	xml := documentXML(t, d)
	for _, want := range []string{
		`<w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve">bold</w:t></w:r>`,
		`<w:instrText xml:space="preserve"> PAGE </w:instrText>`,
		`<w:fldChar w:fldCharType="separate"/>`,
		`<w:gridCol w:w="2000"/><w:gridCol w:w="2000"/>`,
	} {
		if !strings.Contains(xml, want) {
			t.Errorf("missing %s in %s", want, xml)
		}
	}
}

func TestExtractText(t *testing.T) {
	f, err := docbin.OpenBytes(sample().bytes())
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.ExtractText()
	if want := "Hello bold world.\nPage 3\nleft\tright\nAfter.\n"; got != want || err != nil {
		t.Errorf("got %q, %v", got, err)
	}
	rows := 0
	for p := range f.Paragraphs() {
		if p.RowEnd {
			rows++
		}
	}
	if rows != 1 || len(slices.Collect(f.Runs())) == 0 {
		t.Errorf("%d rows", rows)
	}
}

// The files of another package's tests were written by LibreOffice.
func TestEncrypted(t *testing.T) {
	read := func(name string, opts ...docbin.Option) (string, error) {
		f, err := docbin.OpenFile("../officecrypt/testdata/"+name, opts...)
		if err != nil {
			return "", err
		}
		return f.ExtractText()
	}
	plain, err := read("plain.doc")
	if err != nil || !strings.Contains(plain, "quick brown fox") {
		t.Fatalf("%q, %v", plain, err)
	}
	if got, err := read("rc4.doc", docbin.WithPassword("test-password")); got != plain || err != nil {
		t.Errorf("%q, %v", got, err)
	}
	if _, err := read("rc4.doc"); !errors.Is(err, diag.ErrPassword) {
		t.Errorf("without a password: %v", err)
	}
	for _, name := range []string{"plain.doc", "rc4.doc"} {
		b, err := os.ReadFile("../officecrypt/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		saved(t, b, docbin.WithPassword("test-password"))
	}
}

func TestLegacy(t *testing.T) {
	body := "Written long ago.\rIn two paragraphs.\r"
	word := make([]byte, 0x300)
	le.PutUint16(word, 0xA5DC)
	le.PutUint16(word[2:], 101)
	le.PutUint32(word[0x18:], 0x300)
	le.PutUint32(word[0x1C:], uint32(0x300+len(body)))
	le.PutUint32(word[0x34:], uint32(len(body)))
	d, loss := saved(t, compound(map[string][]byte{"WordDocument": append(word, body...)}))
	got, err := d.ExtractText()
	if err != nil || !strings.Contains(got, "Written long ago.") || !strings.Contains(got, "In two paragraphs.") {
		t.Errorf("%q, %v", got, err)
	}
	if loss.Lossless() {
		t.Error("the formatting is not read, which is a loss")
	}

	// Text in the Macintosh character set is read as Windows-1252 and said to be.
	le.PutUint16(word[0x14:], 0x0100)
	f, err := docbin.OpenBytes(compound(map[string][]byte{"WordDocument": append(word, body...)}))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(f.Defects(), func(x diag.Defect) bool { return x.Code == "doc.code-page" }) {
		t.Errorf("%v", f.Defects())
	}
}

func TestDamage(t *testing.T) {
	base := sample().streams()
	patched := func(stream string, at int, value uint32) []byte {
		s := map[string][]byte{}
		for k, v := range base {
			s[k] = slices.Clone(v)
		}
		le.PutUint32(s[stream][at:], value)
		return compound(s)
	}
	pair := func(i int) int { return 154 + 8*i }
	for name, b := range map[string][]byte{
		"no piece table":         patched("WordDocument", pair(33)+4, 0),
		"identifier":             patched("WordDocument", 0, 0x1234),
		"positions out of order": patched("1Table", int(le.Uint32(base["WordDocument"][pair(33):]))+5, 1<<30),
		"not a compound file":    []byte("plain text"),
	} {
		if _, err := docbin.OpenBytes(b); !errors.Is(err, diag.ErrFormat) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, b := range map[string][]byte{
		"section table":   patched("WordDocument", pair(6), 1<<30|1),
		"stylesheet":      patched("WordDocument", pair(1)+4, 40),
		"character pages": patched("1Table", int(le.Uint32(base["WordDocument"][pair(12):])+le.Uint32(base["WordDocument"][pair(12)+4:]))-4, 1<<20),
		"lists":           patched("WordDocument", pair(73)+4, 40),
	} {
		if name == "section table" {
			// A length that the table does not have.
			s := sample().streams()
			le.PutUint32(s["WordDocument"][pair(6)+4:], 100)
			le.PutUint32(s["WordDocument"][pair(6):], 1<<30)
			b = compound(s)
		}
		d, _ := saved(t, b)
		if got, err := d.ExtractText(); err != nil || !strings.Contains(got, "After.") {
			t.Errorf("%s: the text is lost: %q, %v", name, got, err)
		}
		if len(d.Defects()) == 0 {
			t.Errorf("%s: no defect", name)
		}
	}
	// A field with no end is left out with a defect, and its text stays.
	d, _ := saved(t, file{paras: []para{{runs: []textRun{{"\x13", sprm(0x0855, 1)}, {text: "kept"}}, mark: '\r'}}}.bytes())
	if xml := documentXML(t, d); strings.Contains(xml, "fldChar") || !strings.Contains(xml, "kept") || len(d.Defects()) == 0 {
		t.Errorf("%s %v", xml, d.Defects())
	}
}

func TestLimits(t *testing.T) {
	if _, err := docbin.OpenBytes(sample().bytes(), docbin.WithLimits(diag.Limits{MaxPartSize: 100})); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("MaxPartSize: %v", err)
	}
	if _, _, err := docbin.ReadBytes(sample().bytes(), docbin.WithLimits(diag.Limits{MaxTotalSize: 100})); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("MaxTotalSize: %v", err)
	}
	// One long property list in the Data stream, named by many paragraphs.
	var long []byte
	for range 5000 {
		long = append(long, sprm(0x2405, 1)...)
	}
	f := file{data: append(le.AppendUint16(nil, uint16(len(long))), long...)}
	for range 6000 {
		f.paras = append(f.paras, para{papx: sprm(0x6646, 0, 0, 0, 0), mark: '\r'})
	}
	if _, _, err := docbin.ReadBytes(f.bytes()); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("modifiers: %v", err)
	}
	// A piece table that claims more text than the stream holds.
	s := sample().streams()
	at := int(le.Uint32(s["WordDocument"][154+8*33:]))
	le.PutUint32(s["1Table"][at+9:], 1<<30)
	if _, err := docbin.OpenBytes(compound(s)); !errors.Is(err, diag.ErrFormat) {
		t.Errorf("long text: %v", err)
	}
	// Tables nest no deeper than the schema and Word allow.
	deep := para{papx: sprm(0x6649, 0, 0, 1, 0), mark: '\r', runs: []textRun{{text: "deep"}}}
	saved(t, file{paras: []para{deep, text("x")}}.bytes())
}

func FuzzRead(f *testing.F) {
	f.Add(sample().bytes())
	for _, name := range []string{"plain.doc", "rc4.doc"} {
		b, err := os.ReadFile("../officecrypt/testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	lim := diag.Limits{MaxPartSize: 1 << 22, MaxTotalSize: 1 << 24, MaxSpinCount: 1000}
	f.Fuzz(func(t *testing.T, b []byte) {
		file, err := docbin.OpenBytes(b, docbin.WithLimits(lim), docbin.WithPassword("test-password"))
		if err != nil {
			return
		}
		_, _ = file.ExtractText()
		_, _, _ = file.Document()
	})
}

// The streams are fuzzed apart from the compound file that holds them, which
// reaches further into the reader.
func FuzzStreams(f *testing.F) {
	s := sample().streams()
	f.Add(s["WordDocument"], s["1Table"], s["Data"])
	lim := diag.Limits{MaxPartSize: 1 << 20, MaxTotalSize: 1 << 22}
	f.Fuzz(func(t *testing.T, word, table, data []byte) {
		file, err := docbin.OpenBytes(compound(map[string][]byte{"WordDocument": word, "1Table": table, "Data": data}), docbin.WithLimits(lim))
		if err != nil {
			return
		}
		_, _ = file.ExtractText()
		if d, _, err := file.Document(); err == nil {
			if _, err := d.ExtractText(); err != nil && !errors.Is(err, diag.ErrLimit) {
				t.Errorf("the written document does not read: %v", err)
			}
		}
	})
}

// An object whose storage is not in the ObjectPool is lost ([MS-DOC] 2.1.9),
// and the loss report says so as well as the defects.
func TestMissingObjectStorageIsALoss(t *testing.T) {
	field := sprm(0x0855, 1)
	mark := slices.Concat(field, sprm(0x080A, 1), sprm(0x0856, 1), sprm(0x6A03, 0x92, 0x10, 0, 0))
	d, loss := saved(t, file{paras: []para{{runs: []textRun{{"\x13", field}, {text: " EMBED Package "}, {"\x14", mark},
		{text: "kept"}, {"\x15", field}}, mark: '\r'}}}.bytes())
	if loss.Lossless() || len(d.Defects()) == 0 {
		t.Errorf("loss %v, defects %v", loss.Losses(), d.Defects())
	}
}
