package opc_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

const (
	nsTypes  = "http://schemas.openxmlformats.org/package/2006/content-types"
	nsRels   = "http://schemas.openxmlformats.org/package/2006/relationships"
	relDoc   = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument"
	relStyle = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles"
	docType  = "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"
	relsType = "application/vnd.openxmlformats-package.relationships+xml"

	types = `<?xml version="1.0"?><Types xmlns="` + nsTypes + `"><Default Extension="rels" ContentType="` + relsType +
		`"/><Default Extension="bin" ContentType="application/octet-stream"/><Override PartName="/word/document.xml" ContentType="` + docType + `"/></Types>`
	rootRels = `<?xml version="1.0"?><Relationships xmlns="` + nsRels + `"><Relationship Id="rId1" Type="` + relDoc + `" Target="word/document.xml"/></Relationships>`
	document = `<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:x="urn:x"><w:body x:planted="1"><x:unknown/></w:body></w:document>`
)

type entry struct {
	name, data string
	stored     bool
}

func build(t testing.TB, entries ...entry) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Comment: "c:" + e.name}
		if e.stored {
			h.Method = zip.Store
		}
		f, err := w.CreateHeader(h)
		must(t, err)
		_, err = io.WriteString(f, e.data)
		must(t, err)
	}
	must(t, w.SetComment("archive comment"))
	must(t, w.Close())
	return b.Bytes()
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func sample(t testing.TB) []byte {
	return build(t,
		entry{name: "[Content_Types].xml", data: types},
		entry{name: "_rels/.rels", data: rootRels},
		entry{name: "word/document.xml", data: document},
		entry{name: "word/media/a.bin", data: strings.Repeat("\x00\x01", 1000), stored: true},
		entry{name: "word/", data: ""},
	)
}

// compressed returns the stored bytes of every entry.
func compressed(t testing.TB, data []byte) (names []string, raw map[string]string) {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	must(t, err)
	raw = map[string]string{}
	for _, f := range r.File {
		s, err := f.OpenRaw()
		must(t, err)
		b, err := io.ReadAll(s)
		must(t, err)
		names = append(names, f.Name)
		raw[f.Name] = string(b)
	}
	return names, raw
}

func write(t testing.TB, p *opc.Package) []byte {
	t.Helper()
	var b bytes.Buffer
	n, err := p.WriteTo(&b)
	must(t, err)
	if int(n) != b.Len() {
		t.Errorf("WriteTo reported %d of %d bytes", n, b.Len())
	}
	return b.Bytes()
}

func open(t testing.TB, data []byte, opts ...opc.Option) *opc.Package {
	t.Helper()
	p, err := opc.OpenBytes(data, opts...)
	must(t, err)
	return p
}

func codes(p *opc.Package) []string {
	var out []string
	for _, d := range p.Defects() {
		out = append(out, d.Code)
	}
	return out
}

func content(t testing.TB, p *opc.Package, name string) string {
	t.Helper()
	part := p.Part(name)
	if part == nil {
		t.Fatalf("no part %s", name)
	}
	data, err := part.Data()
	must(t, err)
	return string(data)
}

func TestOpenAndSaveUntouched(t *testing.T) {
	in := sample(t)
	p := open(t, in)
	if main := p.MainPart(); main == nil || main.Name() != "/word/document.xml" || main.ContentType() != docType {
		t.Fatalf("MainPart = %v", main)
	}
	if p.Part("/WORD/Document.XML") == nil {
		t.Error("part names should ignore case")
	}
	if got := content(t, p, "/word/document.xml"); got != document {
		t.Errorf("Data = %q", got)
	}
	out := write(t, p)
	names, raw := compressed(t, in)
	outNames, outRaw := compressed(t, out)
	if !slices.Equal(names, outNames) {
		t.Errorf("entries = %v, want %v", outNames, names)
	}
	for name, b := range raw {
		if outRaw[name] != b {
			t.Errorf("%s was recompressed", name)
		}
	}
	z, err := zip.NewReader(bytes.NewReader(out), int64(len(out)))
	must(t, err)
	if z.Comment != "archive comment" || z.File[0].Comment != "c:[Content_Types].xml" {
		t.Errorf("comments lost: %q %q", z.Comment, z.File[0].Comment)
	}
	if !bytes.Equal(out, write(t, open(t, in))) {
		t.Error("output is not deterministic")
	}
	if p.Modified() {
		t.Error("Modified after reading only")
	}
	if got := codes(p); len(got) != 0 {
		t.Errorf("defects = %v", got)
	}
}

func TestEditLeavesOtherEntriesAlone(t *testing.T) {
	in := sample(t)
	p := open(t, in)
	main := p.MainPart()
	edited := strings.Replace(content(t, p, main.Name()), "<x:unknown/>", "<x:unknown/><w:p/>", 1)
	main.SetData([]byte(edited))
	styles, err := p.Add("/word/styles.xml", "application/xml", []byte("<a/>"))
	must(t, err)
	rels, err := main.Relationships()
	must(t, err)
	rel := rels.Add(relStyle, styles)
	rels.AddExternal("urn:link", "http://example.com/?a=1&b=2")
	if rel.ID != "rId1" || rel.Target != "styles.xml" {
		t.Errorf("relationship = %+v", rel)
	}
	out := write(t, p)
	_, raw := compressed(t, in)
	outNames, outRaw := compressed(t, out)
	want := []string{"[Content_Types].xml", "_rels/.rels", "word/document.xml", "word/media/a.bin", "word/", "word/styles.xml", "word/_rels/document.xml.rels"}
	if !slices.Equal(outNames, want) {
		t.Errorf("entries = %v", outNames)
	}
	// The content types did not need to change: .xml had no default, so they did.
	for _, name := range []string{"_rels/.rels", "word/media/a.bin"} {
		if outRaw[name] != raw[name] {
			t.Errorf("%s changed", name)
		}
	}
	q := open(t, out)
	if got := content(t, q, "/word/document.xml"); got != edited {
		t.Errorf("document = %q", got)
	}
	if q.Part("/word/styles.xml").ContentType() != "application/xml" {
		t.Error("content type of the new part lost")
	}
	rels, err = q.MainPart().Relationships()
	must(t, err)
	if first, ok := rels.First(relStyle); !ok || rels.Part(first) != q.Part("/word/styles.xml") || rels.Len() != 2 {
		t.Errorf("relationships = %v", slices.Collect(rels.All()))
	}
	// Removing the last relationship removes the relationships part.
	rels.Remove("rId1")
	rels.Remove("rId2")
	if !q.Remove("/word/styles.xml") {
		t.Error("Remove")
	}
	final, _ := compressed(t, write(t, q))
	if slices.Contains(final, "word/_rels/document.xml.rels") || slices.Contains(final, "word/styles.xml") {
		t.Errorf("entries = %v", final)
	}
	if strings.Contains(content2(t, write(t, q), "[Content_Types].xml"), "styles") {
		t.Error("the override of a removed part stayed")
	}
}

// A part edited through its tree keeps what the editor knows nothing about.
func TestEditThroughTreeKeepsUnknownMarkup(t *testing.T) {
	p := open(t, sample(t))
	part := p.MainPart()
	doc, err := markup.Parse([]byte(content(t, p, part.Name())))
	must(t, err)
	_, err = doc.Root().FirstElement().AppendXML("<w:p/>")
	must(t, err)
	part.SetData(doc.Bytes())
	want := strings.Replace(document, "<x:unknown/>", "<x:unknown/><w:p/>", 1)
	if got := content(t, open(t, write(t, p)), part.Name()); got != want {
		t.Errorf("got %s", got)
	}
}

// Without a default for "rels", every new relationships part is declared.
func TestNewRelationshipsPartIsTyped(t *testing.T) {
	only := `<Types xmlns="` + nsTypes + `"><Default Extension="xml" ContentType="application/xml"/></Types>`
	p := open(t, build(t, entry{name: "[Content_Types].xml", data: only}, entry{name: "d/a.xml", data: "<a/>"}))
	rels, err := p.Part("/d/a.xml").Relationships()
	must(t, err)
	rels.AddExternal("t", "urn:x")
	if got := content2(t, write(t, p), "[Content_Types].xml"); !strings.Contains(got, `PartName="/d/_rels/a.xml.rels"`) {
		t.Errorf("content types = %s", got)
	}
}

func content2(t testing.TB, data []byte, name string) string {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	must(t, err)
	f, err := r.Open(name)
	must(t, err)
	b, err := io.ReadAll(f)
	must(t, err)
	return string(b)
}

func TestNewPackage(t *testing.T) {
	p := opc.New()
	doc, err := p.Add("/word/document.xml", docType, []byte(document))
	must(t, err)
	p.Relationships().Add(relDoc, doc)
	media, err := p.Add("/word/é.bin", "application/octet-stream", nil)
	must(t, err)
	media.SetSource(strings.NewReader("streamed"))
	names, _ := compressed(t, write(t, p))
	if want := []string{"[Content_Types].xml", "_rels/.rels", "word/document.xml", "word/%C3%A9.bin"}; !slices.Equal(names, want) {
		t.Errorf("entries = %v", names)
	}
	media.SetSource(bytes.NewBufferString("streamed"))
	q := open(t, write(t, p))
	if content(t, q, "/word/é.bin") != "streamed" || q.MainPart() == nil || len(q.Defects()) != 0 {
		t.Errorf("reopened: %v", q.Defects())
	}
	for _, name := range []string{"word/x", "/a/", "/a./b", "/_rels/.rels", "/[Content_Types].xml", "/word/document.XML",
		"/word/document.xml/x.xml", "/word", "/[trash]/0.dat"} {
		if _, err := p.Add(name, "application/xml", nil); !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("Add(%q) = %v", name, err)
		}
	}
}

func TestTargetsAboveTheRootStopThere(t *testing.T) {
	p := open(t, sample(t))
	rels, err := p.MainPart().Relationships()
	must(t, err)
	if name, ok := rels.Resolve(opc.Relationship{Target: "../../../bar.xml"}); !ok || name != "/bar.xml" {
		t.Errorf("Resolve = %q, %v", name, ok)
	}
}

func TestEncodedPartNames(t *testing.T) {
	// ECMA-376 Part 2, 6.2.2.2.
	names := []string{"/word/%41.xml", "/word/%7e.xml", "/word/a%2Fb.xml", "/word/a%5Cb.xml", "/word%2Fa.xml"}
	for _, name := range names {
		if _, err := opc.New().Add(name, "application/xml", nil); !errors.Is(err, diag.ErrInvalid) || opc.ValidName(name) {
			t.Errorf("%s was accepted: %v", name, err)
		}
	}
	if _, err := opc.New().Add("/word/a%20b.xml", "application/xml", nil); err != nil {
		t.Errorf("an encoded space: %v", err)
	}

	// A file that has such a name is still read, and the repair reported.
	override := strings.Replace(types, "/word/document.xml", "/word/%64ocument.xml", 1)
	for what, data := range map[string][]byte{
		"zip item": build(t, entry{name: "[Content_Types].xml", data: types}, entry{name: "word/%64ocument.xml", data: document}),
		"override": build(t, entry{name: "[Content_Types].xml", data: override}, entry{name: "word/document.xml", data: document}),
		"flat part": []byte(`<p:package xmlns:p="http://schemas.microsoft.com/office/2006/xmlPackage">` +
			`<p:part p:name="/word/%64ocument.xml" p:contentType="` + docType + `"><p:xmlData><a/></p:xmlData></p:part></p:package>`),
	} {
		p := open(t, data)
		if part := p.Part("/word/document.xml"); part == nil || part.ContentType() != docType {
			t.Errorf("%s: the part was not read", what)
		}
		if got := codes(p); !slices.Equal(got, []string{"packaging.invalid-part-name"}) {
			t.Errorf("%s: defects = %v", what, got)
		}
	}
}

func TestStrict(t *testing.T) {
	strict := strings.Replace(rootRels, relDoc, "http://purl.oclc.org/ooxml/officeDocument/relationships/officeDocument", 1)
	p := open(t, build(t, entry{name: "[Content_Types].xml", data: types}, entry{name: "_rels/.rels", data: strict},
		entry{name: "word/document.xml", data: document}))
	if !p.Strict() || p.MainPart() == nil {
		t.Error("a Strict package was not recognised")
	}
}

func TestDefects(t *testing.T) {
	badTypes := `<Types xmlns="` + nsTypes + `"><Default Extension="rels" ContentType="` + relsType + `"/>` +
		`<Default Extension="RELS" ContentType="x"/><Override ContentType="y"/><Override PartName="/a.xml" ContentType="a/b"/><oops`
	badRels := `<Relationships xmlns="` + nsRels + `">` +
		`<Relationship Id="1" Type="t" Target="a.xml"/><Relationship Id="1" Type="t" Target="a.xml"/>` +
		`<Relationship Type="t" Target="a.xml"/><Relationship Id="2" Type="t" Target="a%2Fb" />` +
		`<Relationship Id="3" Type="t" Target="gone.xml" TargetMode="Sideways"/></Relationships>`
	p := open(t, build(t,
		entry{name: "[Content_Types].xml", data: badTypes},
		entry{name: "_rels/.rels", data: badRels},
		entry{name: "a.xml", data: "<a/>"},
		entry{name: "a.xml", data: "<b/>"},
		entry{name: "A.xml", data: "<c/>"},
		entry{name: "b/[0].piece", data: ""},
		entry{name: "c.unknown", data: ""},
	))
	want := []string{
		"packaging.duplicate-content-type", "packaging.bad-content-type-entry", "packaging.bad-content-types",
		"packaging.duplicate-part-name", "packaging.part-name-case-collision", "packaging.interleaved-part",
		"packaging.duplicate-relationship-id", "packaging.bad-relationship", "packaging.bad-relationship-target",
		"packaging.bad-relationship-target-mode", "packaging.dangling-relationship", "packaging.missing-content-type",
	}
	got := codes(p)
	slices.Sort(got)
	slices.Sort(want)
	// The case-colliding and duplicate zip entries are listed once each.
	if !slices.Equal(got, want) {
		t.Errorf("defects:\n%v\nwant\n%v", got, want)
	}
	if content(t, p, "/a.xml") != "<a/>" || p.Relationships().Len() != 3 {
		t.Error("what was sound was not kept")
	}
	// What is not exposed is still written.
	names, _ := compressed(t, write(t, p))
	if len(names) != 7 {
		t.Errorf("entries = %v", names)
	}
}

func TestRefused(t *testing.T) {
	cases := []struct {
		data []byte
		code string
	}{
		{[]byte("hello"), "packaging.not-a-package"},
		{[]byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1"), "packaging.not-a-package"},
		{build(t, entry{name: "a", data: ""}), "packaging.missing-content-types"},
		{build(t, entry{name: "[Content_Types].xml", data: "<!DOCTYPE x><Types/>"}), "packaging.dtd-refused"},
		{[]byte("<a/>"), "packaging.bad-flat-opc"},
		{[]byte("PK\x03\x04junk"), "packaging.damaged"},
	}
	for _, c := range cases {
		_, err := opc.OpenBytes(c.data)
		var e *diag.Error
		if !errors.As(err, &e) || e.Defect.Code != c.code {
			t.Errorf("%.20q: err = %v, want %s", c.data, err, c.code)
		}
	}
}

func limitCases(t testing.TB) map[string]struct {
	data []byte
	lim  diag.Limits
} {
	bomb := build(t, entry{name: "[Content_Types].xml", data: types}, entry{name: "z.bin", data: strings.Repeat("\x00", 40<<20)})
	many := []entry{{name: "[Content_Types].xml", data: types}}
	for i := range 200 {
		many = append(many, entry{name: strings.Repeat("n", i+1), data: ""})
	}
	return map[string]struct {
		data []byte
		lim  diag.Limits
	}{
		"MaxExpansionRatio": {bomb, diag.Limits{}},
		"MaxTotalSize":      {sample(t), diag.Limits{MaxTotalSize: 100}},
		"MaxParts":          {build(t, many...), diag.Limits{MaxParts: 10}},
		"MaxPartSize":       {sample(t), diag.Limits{MaxPartSize: 100}},
		"MaxXMLDepth":       {sample(t), diag.Limits{MaxXMLDepth: 1}},
		"MaxXMLAttributes":  {sample(t), diag.Limits{MaxXMLAttributes: 1}},
		"MaxXMLNameLength":  {sample(t), diag.Limits{MaxXMLNameLength: 4}},
	}
}

func TestLimits(t *testing.T) {
	for name, c := range limitCases(t) {
		_, err := opc.OpenBytes(c.data, opc.WithLimits(c.lim))
		var e *diag.LimitError
		if !errors.As(err, &e) || e.Limit != name {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

// A declared size that the content exceeds must not be believed past it.
func TestLyingSize(t *testing.T) {
	data := sample(t)
	// The central directory entry of word/document.xml: its uncompressed size
	// is 22 bytes before the name.
	cd := bytes.Index(data, []byte("PK\x01\x02"))
	i := cd + bytes.Index(data[cd:], []byte("word/document.xml")) - 46
	data[i+24], data[i+25] = 5, 0
	p := open(t, data)
	if _, err := p.Part("/word/document.xml").Data(); !errors.Is(err, diag.ErrFormat) {
		t.Errorf("err = %v", err)
	}
}

func TestRecoversWithoutDirectory(t *testing.T) {
	data := sample(t)
	cut := data[:bytes.Index(data, []byte("PK\x01\x02"))]
	p := open(t, cut)
	if content(t, p, "/word/document.xml") != document || !slices.Contains(codes(p), "packaging.zip-damaged") {
		t.Errorf("defects = %v", p.Defects())
	}
	q := open(t, write(t, p))
	if content(t, q, "/word/document.xml") != document || slices.Contains(codes(q), "packaging.zip-damaged") {
		t.Errorf("rewritten: %v", q.Defects())
	}
}

func TestSaveFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.docx")
	must(t, os.WriteFile(path, sample(t), 0o600))
	p, err := opc.OpenFile(path)
	must(t, err)
	defer p.Close()
	p.MainPart().SetData([]byte("<a/>"))
	must(t, p.SaveFile(path))
	// The package stays usable after replacing its own file.
	if content(t, p, "/word/media/a.bin") == "" {
		t.Error("an unread part was lost")
	}
	must(t, p.SaveFile(path))
	q, err := opc.OpenFile(path)
	must(t, err)
	defer q.Close()
	if content(t, q, "/word/document.xml") != "<a/>" {
		t.Error("not saved")
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Errorf("mode = %v", st.Mode())
	}
	before, _ := os.ReadFile(path)
	broken, _ := q.Add("/b.xml", "application/xml", nil)
	broken.SetSource(failing{})
	if err := q.SaveFile(path); err == nil {
		t.Error("the failure was not reported")
	}
	after, _ := os.ReadFile(path)
	if left, _ := os.ReadDir(filepath.Dir(path)); len(left) != 1 || !bytes.Equal(before, after) {
		t.Errorf("a failed save left %d files", len(left))
	}
}

type failing struct{}

func (failing) WriteTo(io.Writer) (int64, error) { return 0, errors.New("no") }

func TestFlat(t *testing.T) {
	p := open(t, sample(t))
	var flat bytes.Buffer
	_, err := p.WriteFlatTo(&flat)
	must(t, err)
	if !strings.Contains(flat.String(), `<?mso-application progid="Word.Document"?>`) {
		t.Error("no mso-application instruction")
	}
	f := open(t, flat.Bytes())
	if !f.Flat() || f.MainPart() == nil || len(f.Defects()) != 0 {
		t.Fatalf("flat: %v", f.Defects())
	}
	media := strings.Repeat("\x00\x01", 1000)
	if content(t, f, "/word/media/a.bin") != media || !strings.Contains(content(t, f, "/word/document.xml"), `x:planted="1"`) {
		t.Error("content changed in the flat form")
	}
	if !bytes.Equal(write(t, f), flat.Bytes()) {
		t.Error("an untouched flat package was rewritten")
	}
	z := &bytes.Buffer{}
	_, err = f.WriteZipTo(z)
	must(t, err)
	if content(t, open(t, z.Bytes()), "/word/media/a.bin") != media {
		t.Error("flat to zip lost content")
	}
	// An edit keeps the other parts as they were written.
	_, rest, _ := strings.Cut(flat.String(), `pkg:name="/word/media/a.bin"`)
	rest, _, _ = strings.Cut(rest, "</pkg:part>")
	f.MainPart().SetData([]byte("<a/>"))
	out := string(write(t, f))
	if !strings.Contains(out, rest) || !strings.Contains(out, "<pkg:xmlData><a/></pkg:xmlData>") {
		t.Errorf("edited flat = %s", out)
	}
	if content(t, open(t, []byte(out)), "/word/document.xml") != "<a/>" {
		t.Error("edit lost")
	}
}

func TestFlatInheritedNamespace(t *testing.T) {
	in := `<p:package xmlns:p="http://schemas.microsoft.com/office/2006/xmlPackage" xmlns:o="urn:o">` +
		`<p:part p:name="/a.xml" p:contentType="application/xml"><p:xmlData> <o:a/> </p:xmlData></p:part>` +
		`<p:part p:name="/b.bin" p:contentType="a/b"><p:binaryData>***</p:binaryData></p:part></p:package>`
	p := open(t, []byte(in))
	if got := content(t, p, "/a.xml"); got != `<o:a xmlns:o="urn:o"/>` {
		t.Errorf("part = %s", got)
	}
	if !slices.Equal(codes(p), []string{"packaging.bad-flat-part"}) {
		t.Errorf("defects = %v", codes(p))
	}
}

func FuzzOpen(f *testing.F) {
	lim := diag.Limits{MaxTotalSize: 1 << 20, MaxPartSize: 1 << 18, MaxParts: 64, MaxXMLDepth: 32, MaxXMLNodes: 4096}
	data := sample(f)
	f.Add(data)
	f.Add(data[:len(data)/2])
	var flat bytes.Buffer
	_, err := open(f, data).WriteFlatTo(&flat)
	must(f, err)
	f.Add(flat.Bytes())
	// One input beyond each limit.
	f.Add(build(f, entry{name: "[Content_Types].xml", data: types}, entry{name: "z", data: strings.Repeat("0", 2<<20)}))
	f.Add(build(f, entry{name: "[Content_Types].xml", data: types}, entry{name: "z", data: strings.Repeat("0", 300<<10)}))
	for name, c := range limitCases(f) {
		if name != "MaxExpansionRatio" { // too large for a seed; TestLimits covers it
			f.Add(c.data)
		}
	}
	f.Add(build(f, entry{name: "[Content_Types].xml", data: strings.Repeat("<a>", 33)}))
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := opc.OpenBytes(data, opc.WithLimits(lim))
		if err != nil {
			return
		}
		for part := range p.Parts() {
			part.Data()
			part.Relationships()
		}
		var out bytes.Buffer
		if _, err := p.WriteTo(&out); err != nil {
			return // damaged entries cannot be copied
		}
		if _, err := opc.OpenBytes(out.Bytes()); err != nil && !errors.Is(err, diag.ErrLimit) {
			t.Fatalf("what was written does not open: %v", err)
		}
	})
}

func BenchmarkOpenSave(b *testing.B) {
	data := build(b,
		entry{name: "[Content_Types].xml", data: types},
		entry{name: "_rels/.rels", data: rootRels},
		entry{name: "word/document.xml", data: strings.Repeat(document, 2000)},
		entry{name: "word/media/a.bin", data: strings.Repeat("\x00\x01", 1<<19), stored: true},
	)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		p, err := opc.OpenBytes(data)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := p.WriteTo(io.Discard); err != nil {
			b.Fatal(err)
		}
	}
}
