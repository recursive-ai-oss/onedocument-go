package format_test

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
)

func zipped(t testing.TB, files ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for i := 0; i < len(files); i += 2 {
		f, err := w.Create(files[i])
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(files[i+1]))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func ooxml(t testing.TB, main, rel string) []byte {
	return zipped(t,
		"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/x/main" ContentType="`+main+`"/></Types>`,
		"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="a" Type="`+rel+`" Target="x/main"/></Relationships>`,
		"x/main", "<a/>")
}

// compound builds a minimal compound file: a header, one FAT sector and one
// directory sector holding the root and up to three streams.
func compound(names ...string) []byte {
	le := binary.LittleEndian
	b := make([]byte, 3*512)
	copy(b, "\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1")
	le.PutUint16(b[26:], 3)
	le.PutUint16(b[28:], 0xFFFE)     // byte order
	le.PutUint16(b[32:], 6)          // mini sectors of 64 bytes
	le.PutUint32(b[56:], 4096)       // the mini stream cutoff
	le.PutUint32(b[60:], 0xFFFFFFFE) // no mini FAT
	le.PutUint16(b[30:], 9)
	le.PutUint32(b[44:], 1)          // one FAT sector
	le.PutUint32(b[48:], 1)          // the directory is sector 1
	le.PutUint32(b[68:], 0xFFFFFFFE) // no DIFAT sectors
	le.PutUint32(b[76:], 0)          // the FAT is sector 0
	le.PutUint32(b[512:], 0xFFFFFFFD)
	le.PutUint32(b[516:], 0xFFFFFFFE)
	entry := func(i int, name string, kind byte, child, right uint32) {
		e := b[1024+128*i:]
		u := utf16.Encode([]rune(name))
		for k, c := range u {
			le.PutUint16(e[2*k:], c)
		}
		le.PutUint16(e[64:], uint16(2*len(u)+2))
		e[66] = kind
		le.PutUint32(e[68:], 0xFFFFFFFF)
		le.PutUint32(e[72:], right)
		le.PutUint32(e[76:], child)
	}
	entry(0, "Root Entry", 5, 1, 0xFFFFFFFF)
	for i, name := range names {
		right := uint32(i + 2)
		if i == len(names)-1 {
			right = 0xFFFFFFFF
		}
		entry(i+1, name, 2, 0xFFFFFFFF, right)
	}
	return b
}

const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument"

func samples(t testing.TB) []struct {
	name string
	data []byte
	want format.Info
} {
	type s = struct {
		name string
		data []byte
		want format.Info
	}
	is := func(f format.Format) format.Info { return format.Info{Format: f} }
	text := func(name, data string, f format.Format) s { return s{name, []byte(data), is(f)} }
	flat := func(main string) string {
		return `<?xml version="1.0"?><?mso-application progid="x"?><pkg:package xmlns:pkg="http://schemas.microsoft.com/office/2006/xmlPackage">` +
			`<pkg:part pkg:name="/_rels/.rels" pkg:contentType="application/vnd.openxmlformats-package.relationships+xml"><pkg:xmlData>` +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="a" Type="` + rel + `" Target="x"/></Relationships>` +
			`</pkg:xmlData></pkg:part><pkg:part pkg:name="/x" pkg:contentType="` + main + `"><pkg:xmlData><a/></pkg:xmlData></pkg:part></pkg:package>`
	}
	const (
		o    = "application/vnd.openxmlformats-officedocument."
		ms   = "application/vnd.ms-"
		odf  = "application/vnd.oasis.opendocument."
		off  = `xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"`
		mani = `<m:manifest xmlns:m="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0"><m:file-entry m:full-path="/" m:media-type="`
	)
	return []s{
		{"docx", ooxml(t, o+"wordprocessingml.document.main+xml", rel), is(format.DOCX)},
		{"strict xlsx", ooxml(t, o+"spreadsheetml.sheet.main+xml", "http://purl.oclc.org/ooxml/officeDocument/relationships/officeDocument"), is(format.XLSX)},
		{"xlsb", ooxml(t, ms+"excel.sheet.binary.macroEnabled.main", rel), is(format.XLSB)},
		{"pptm", ooxml(t, ms+"powerpoint.presentation.macroEnabled.main+xml", rel), is(format.PPTM)},
		{"dotm", ooxml(t, ms+"word.template.macroEnabledTemplate.main+xml", rel), is(format.DOTM)},
		{"ppsx", ooxml(t, o+"presentationml.slideshow.main+xml", rel), is(format.PPSX)},
		{"odt", zipped(t, "mimetype", odf+"text"), is(format.ODT)},
		{"ods template", zipped(t, "mimetype", odf+"spreadsheet-template"), is(format.OTS)},
		text("pdf", "%PDF-1.7\n", format.PDF),
		text("png", "\x89PNG\r\n\x1a\n\x00\x00", format.PNG),
		text("jpeg", "\xff\xd8\xff\xe0\x00", format.JPEG),
		text("tiff", "II*\x00\x08", format.TIFF),
		text("webp", "RIFF\x04\x00\x00\x00WEBP", format.WebP),
		text("svg", `<svg xmlns="http://www.w3.org/2000/svg"/>`, format.SVG),
		{"odp without mimetype", zipped(t, "content.xml", "<a/>", "META-INF/manifest.xml", mani+odf+`presentation"/></m:manifest>`), is(format.ODP)},
		{"doc", compound("WordDocument", "1Table"), is(format.DOC)},
		{"xls", compound("Workbook"), is(format.XLS)},
		{"xls5", compound("Book"), format.Info{Format: format.XLS, Legacy: true}},
		{"ppt", compound("Current User", "PowerPoint Document"), is(format.PPT)},
		{"encrypted", compound("EncryptionInfo", "EncryptedPackage"), format.Info{Encrypted: true}},
		{"biff2", []byte{9, 0, 4, 0, 0, 0, 0x10, 0}, format.Info{Format: format.XLS, Legacy: true}},
		{"flat opc", []byte(flat(o + "wordprocessingml.document.main+xml")), format.Info{Format: format.DOCX, Flat: true}},
		text("fodt", `<office:document `+off+` office:mimetype="`+odf+`text"/>`, format.FODT),
		text("fods", "\xEF\xBB\xBF<?xml version=\"1.0\"?>\n<office:document "+off+` office:mimetype="`+odf+`spreadsheet"/>`, format.FODS),
		text("wordml", `<w:wordDocument xmlns:w="http://schemas.microsoft.com/office/word/2003/wordml"/>`, format.WordML2003),
		text("sheetml", `<?xml version="1.0"?><Workbook xmlns="urn:schemas-microsoft-com:office:spreadsheet"/>`, format.SpreadsheetML2003),
		text("rtf", `{\rtf1\ansi hello}`, format.RTF),
		text("html", "<!-- c -->\n<!DOCTYPE html><html><br>", format.HTML),
		text("html fragment", strings.Repeat("<p>", 1000), format.HTML),
		text("xhtml", `<?xml version="1.0"?><html xmlns="http://www.w3.org/1999/xhtml"/>`, format.HTML),
		text("csv", "a,b,c\n1,\"x,\ny\",3\n", format.CSV),
		text("csv semicolons", "a;b\r\n1,5;2", format.CSV),
		text("tsv", "a\tb\n1\t2\n", format.TSV),
		{"utf-16 tsv", []byte("\xFF\xFEa\x00\t\x00b\x00\n\x00c\x00\t\x00d\x00"), is(format.TSV)},
	}
}

var unknown = []string{"", "hello", "# Title\n\nSome *text*, with a comma.\n", "a,b\nc\n", "one,line\n",
	"<svg/>", "<a>", "PK\x03\x04", "\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1"}

func TestDetect(t *testing.T) {
	for _, s := range samples(t) {
		got, err := format.DetectBytes(s.data)
		if err != nil || got != s.want {
			t.Errorf("%s: %v %+v, want %v", s.name, got.Format, err, s.want.Format)
		}
	}
	for _, s := range unknown {
		got, err := format.DetectBytes([]byte(s))
		if !errors.Is(err, diag.ErrFormat) || got != (format.Info{}) {
			t.Errorf("%q: %v, %v", s, got.Format, err)
		}
	}
}

func TestDetectReportsLimits(t *testing.T) {
	data := zipped(t, "[Content_Types].xml", "<Types/>", "z", strings.Repeat("\x00", 40<<20))
	if _, err := format.Detect(bytes.NewReader(data), int64(len(data)), diag.Limits{}); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("err = %v", err)
	}
	longName := []byte("<" + strings.Repeat("n", 2000) + "/>")
	if _, err := format.DetectBytes(longName); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("err = %v", err)
	}
}

func FuzzDetect(f *testing.F) {
	lim := diag.Limits{MaxTotalSize: 1 << 20, MaxPartSize: 1 << 18, MaxParts: 16, MaxXMLDepth: 32, MaxXMLAttributes: 16, MaxXMLNameLength: 128}
	for _, s := range samples(f) {
		f.Add(s.data)
	}
	for _, s := range unknown {
		f.Add([]byte(s))
	}
	// One input beyond each limit.
	f.Add(zipped(f, "[Content_Types].xml", "<Types/>", "z", strings.Repeat("0", 2<<20)))
	f.Add([]byte(strings.Repeat("<a>", 33)))
	f.Add([]byte("<a" + strings.Repeat(" b=''", 17) + "/>"))
	f.Add([]byte("<" + strings.Repeat("n", 129) + "/>"))
	var names []string
	for i := range 20 {
		names = append(names, strings.Repeat("f", i+1), "")
	}
	f.Add(zipped(f, names...))
	f.Add(compound("a", "b", "c"))
	f.Fuzz(func(t *testing.T, data []byte) {
		info, err := format.Detect(bytes.NewReader(data), int64(len(data)), lim)
		if err == nil && info.Format == format.Unknown && !info.Encrypted {
			t.Fatal("neither a format nor an error")
		}
	})
}
