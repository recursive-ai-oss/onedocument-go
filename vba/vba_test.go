package vba

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/rand/v2"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/zipio"
	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/ole/propset"
	"recursiveai.org/go/onedocument/opc"
)

// [MS-OVBA] 3.2: text and its compressed form.
func TestCompressionExamples(t *testing.T) {
	for plain, packed := range map[string]string{
		"abcdefghijklmnopqrstuv.": "0119b000616263646566676800696a6b6c6d6e6f70007172737475762e",
		"#aaabcdefaaaaghijaaaaaklaaamnopqaaaaaaaaaaaarstuvwxyzaaa": "012fb000236161616263646582660070" +
			"61676869 6a013808616b6c00306d6e6f",
		strings.Repeat("a", 73): "0103b002614500",
	} {
		got := Compress([]byte(plain))
		if want, err := hex.DecodeString(packed); err == nil && !bytes.Equal(got, want) {
			t.Errorf("%q: compressed %x, want %x", plain, got, want)
		}
		back, err := Decompress(got, 0)
		if err != nil || string(back) != plain {
			t.Errorf("%q: got %q, %v", plain, back, err)
		}
	}
}

func TestCompressionRoundTrip(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, n := range []int{0, 1, 2, 3, 3640, 3900, 4095, 4096, 4097, 9000} {
		for _, alphabet := range []int{2, 256} {
			plain := make([]byte, n)
			for i := range plain {
				plain[i] = byte(r.IntN(alphabet))
			}
			back, err := Decompress(Compress(plain), 0)
			if err != nil || !bytes.Equal(back, plain) {
				t.Errorf("%d bytes of %d values: %d back, %v", n, alphabet, len(back), err)
			}
		}
	}
	if out, err := Decompress(Compress(make([]byte, 9000)), 5000); len(out) != 5000 || !errors.Is(err, diag.ErrLimit) {
		t.Errorf("bounded: %d bytes, %v", len(out), err)
	}
}

func sample() *Project {
	p := NewProject("Sample")
	p.Description = `says "hello"`
	p.References = []Reference{
		{Kind: Registered, Name: "stdole", Libid: `*\G{00020430-0000-0000-C000-000000000046}#2.0#0#stdole2.tlb#OLE`},
		{Kind: ProjectReference, Name: "Lib", Libid: `*\CC:\lib.xlsm`, RelativeLibid: `*\Clib.xlsm`, Major: 7, Minor: 3},
		{Kind: Control, Name: "MSForms", Libid: "extended", TwiddledLibid: "twiddled", TypeLib: [16]byte{1}, Cookie: 9},
		{Kind: Original, Name: "Ctl", Libid: "original", Control: &Reference{Kind: Control, Name: "Ctl", Libid: "e", TwiddledLibid: "t", TypeLib: [16]byte{2}}},
	}
	p.AddModule("Module1", Standard, "Sub A()\r\n    MsgBox \"café\"\r\nEnd Sub\r\n")
	p.AddModule("Class1", Class, "Public N As Long\r\n")
	return p
}

func packed(t *testing.T, p *Project) []byte {
	t.Helper()
	f, err := p.Compound()
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := f.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func open(t *testing.T, b []byte, opts ...Option) *File {
	t.Helper()
	f, err := OpenBytes(b, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func saved(t *testing.T, f *File) []byte {
	t.Helper()
	var b bytes.Buffer
	if _, err := f.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// same checks that the project of f holds what want does.
func same(t *testing.T, f *File, want *Project) {
	t.Helper()
	p := f.Project()
	if p == nil {
		t.Fatal("no project")
	}
	if len(f.Defects()) > 0 {
		t.Errorf("defects: %v", f.Defects())
	}
	if p.Name != want.Name || p.Description != want.Description || len(p.Modules) != len(want.Modules) {
		t.Fatalf("got %q %q with %d modules", p.Name, p.Description, len(p.Modules))
	}
	for i, m := range p.Modules {
		w := want.Modules[i]
		if m.Name != w.Name || m.Kind != w.Kind || m.Source != w.Source || !m.SourceAvailable || m.TextOffset != 0 {
			t.Errorf("module %d: %q %v %q", i, m.Name, m.Kind, m.Source)
		}
	}
}

func TestWriteAndRead(t *testing.T) {
	want := sample()
	b := packed(t, want)
	f := open(t, b)
	same(t, f, want)
	for i, r := range f.Project().References {
		w := want.References[i]
		if w.Control != nil {
			if r.Control == nil || *r.Control != *w.Control {
				t.Errorf("reference %d: control %+v", i, r.Control)
			}
			r.Control, w.Control = nil, nil
		}
		if r != w {
			t.Errorf("reference %d: got %+v, want %+v", i, r, w)
		}
	}
	// Writing what was read gives the same bytes.
	if !bytes.Equal(packed(t, f.Project()), b) {
		t.Error("a second writing differs")
	}
}

// compiled is a project as an application leaves it: compiled code before the
// source, a cache, a signature and a form.
func compiled(t *testing.T) []byte {
	t.Helper()
	p := sample()
	p.AddModule("Form1", Designer, "' form\r\n")
	f, err := p.Compound()
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := f.ReadFile("VBA/dir")
	plain, _ := Decompress(dir, 0)
	// The first MODULEOFFSET record says 5 bytes come before the source.
	at := bytes.Index(plain, []byte{recOffset, 0, 4, 0, 0, 0, 0, 0, 0, 0})
	plain[at+6] = 5
	module, _ := f.ReadFile("VBA/Module1")
	for name, data := range map[string][]byte{
		"VBA/dir":              Compress(plain),
		"VBA/Module1":          append([]byte("PCODE"), module...),
		"VBA/_VBA_PROJECT":     {0xCC, 0x61, 0xB2, 0, 0, 0, 0},
		"VBA/__SRP_0":          []byte("cache"),
		"\x05DigitalSignature": []byte("signed"),
		"Form1/\x03VBFrame":    []byte("frame"),
	} {
		if err := f.SetStream(name, data); err != nil {
			t.Fatal(err)
		}
	}
	var b bytes.Buffer
	if _, err := f.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestEditLeavesNoCompiledCodeOrSignature(t *testing.T) {
	f := open(t, compiled(t))
	p := f.Project()
	if !p.HasPCode || len(p.Signatures) != 1 || len(p.Designers) != 1 {
		t.Fatalf("read: pcode %v, signatures %v, forms %v", p.HasPCode, p.Signatures, p.Designers)
	}
	p.Module("Module1").Source = "Attribute VB_Name = \"Module1\"\r\nSub B()\r\nEnd Sub\r\n"
	p.RenameModule("Form1", "Form2")
	lost, err := f.SetProject(p)
	if err != nil {
		t.Fatal(err)
	}
	if l := lost.Losses(); len(l) != 1 || l[0].Code != "vba.signature" {
		t.Errorf("the lost signature is not reported: %+v", l)
	}
	same(t, f, p)
	if q := f.Project(); q.HasPCode || len(q.Signatures) != 0 || strings.Join(q.Designers, ",") != "Form2" {
		t.Errorf("written: pcode %v, signatures %v, forms %v", q.HasPCode, q.Signatures, q.Designers)
	}
	for _, name := range []string{"VBA/__SRP_0", "\x05DigitalSignature", "Form1", "VBA/Form1"} {
		if _, ok := f.cf.Stat(name); ok {
			t.Errorf("%q is still there", name)
		}
	}
	if b, _ := f.cf.ReadFile("Form2/\x03VBFrame"); string(b) != "frame" {
		t.Errorf("the form's frame is %q", b)
	}
}

func TestProtection(t *testing.T) {
	p := sample()
	p.Protection = Protection{UserProtected: true, VBEProtected: true, Hidden: true}
	if err := p.Protection.SetPassword([]byte("secret"), bytes.NewReader([]byte{0, 1, 0, 2})); err != nil {
		t.Fatal(err)
	}
	f := open(t, packed(t, p))
	got := f.Project().Protection
	if got != p.Protection || !got.HasPassword() || !got.Locked() {
		t.Errorf("got %+v", got)
	}
	f.Project().Protection = Protection{}
	if _, err := f.SetProject(f.Project()); err != nil {
		t.Fatal(err)
	}
	if got := f.Project().Protection; got.Locked() || got.Hidden {
		t.Errorf("cleared: %+v", got)
	}
}

func TestCodePage(t *testing.T) {
	p := sample()
	p.Module("Module1").Source += "' жук\r\n"
	if _, err := p.Compound(); !errors.Is(err, diag.ErrInvalid) {
		t.Fatalf("text the page cannot hold: %v", err)
	}
	p.CodePage = 1251
	p.Module("Module1").Source = "Attribute VB_Name = \"Module1\"\r\n' жук\r\n"
	same(t, open(t, packed(t, p)), p)
}

func TestRefusedNames(t *testing.T) {
	for _, name := range []string{"", "a/b", "a\r\nModule=b", "dir", strings.Repeat("x", 32), "module1"} {
		p := sample()
		p.Modules = append(p.Modules, &Module{Name: name, Source: "'"})
		if _, err := p.Compound(); !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestLimits(t *testing.T) {
	b := packed(t, sample())
	if _, err := OpenBytes(b, WithLimits(diag.Limits{MaxRecords: 1})); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("records: %v", err)
	}
	// Many modules that name one stream share one budget.
	p := NewProject("P")
	for i := range 20 {
		p.AddModule("M"+string(rune('a'+i)), Standard, strings.Repeat("'", 4000))
	}
	if _, err := OpenBytes(packed(t, p), WithLimits(diag.Limits{MaxTotalSize: 40000})); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("total: %v", err)
	}
}

func packageOf(t *testing.T, mainType string) []byte {
	t.Helper()
	pkg := opc.New()
	part, err := pkg.Add("/word/document.xml", mainType, []byte("<d/>"))
	if err != nil {
		t.Fatal(err)
	}
	pkg.Relationships().Add("http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument", part)
	var b bytes.Buffer
	if _, err := pkg.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestAddAndRemoveInPackage(t *testing.T) {
	for _, k := range mainTypes {
		if k.without == "" {
			continue
		}
		f := open(t, packageOf(t, k.without))
		if f.Project() != nil {
			t.Fatal("a project from nowhere")
		}
		if _, err := f.SetProject(sample()); err != nil {
			t.Fatal(err)
		}
		g := open(t, saved(t, f))
		same(t, g, sample())
		if g.Format() != k.withForm {
			t.Errorf("added: %v, want %v", g.Format(), k.withForm)
		}
		report, err := g.Remove()
		if err != nil || !report.HadProject || report.Output != k.withoutForm || len(report.Modules) != 2 {
			t.Fatalf("%+v, %v", report, err)
		}
		if h := open(t, saved(t, g)); h.Project() != nil || h.Format() != k.withoutForm {
			t.Errorf("removed: %v", h.Format())
		}
	}
}

// compound writes a compound file of the streams.
func compound(t testing.TB, streams map[string][]byte) []byte {
	f := ole.New()
	for name, data := range streams {
		if err := f.SetStream(name, data); err != nil {
			t.Fatal(err)
		}
	}
	var b bytes.Buffer
	if _, err := f.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func summary(t testing.TB) []byte {
	set := propset.NewSet(propset.DocumentSummaryInformation)
	if err := set.Set(pidSignature, propset.TypeBlob, []byte("signed")); err != nil {
		t.Fatal(err)
	}
	b, err := (&propset.Stream{Sets: []*propset.Set{set}}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func biff(kind uint16, body ...byte) []byte {
	b := binary.LittleEndian.AppendUint16(nil, kind)
	return append(binary.LittleEndian.AppendUint16(b, uint16(len(body))), body...)
}

// workbook is globals with one sheet record, then the sheet.
func workbook() []byte {
	head := append(biff(biffBOF, 0, 6, 5, 0), biff(0x0042, 0xB0, 4)...)
	sheetAt := len(head) + 4 + 8 + 4
	head = append(head, biff(biffBoundSheet, byte(sheetAt), 0, 0, 0, 0, 0, 1, 0)...)
	head = append(head, biff(biffEOF)...)
	return append(append(head, biff(biffBOF, 0, 6, 0x10, 0)...), biff(biffEOF)...)
}

func TestAddAndRemoveInWorkbook(t *testing.T) {
	f := open(t, compound(t, map[string][]byte{"Workbook": workbook(), "\x05DocumentSummaryInformation": summary(t)}))
	if _, err := f.SetProject(sample()); err != nil {
		t.Fatal(err)
	}
	g := open(t, saved(t, f))
	same(t, g, sample())
	book, _ := g.cf.ReadFile("Workbook")
	if !bytes.Contains(book, biff(biffObProj)) || bytes.Index(book, biff(biffObProj)) > bytes.Index(book, []byte{0x85, 0, 8, 0}) {
		t.Errorf("ObProj is not before the sheets: %x", book)
	}
	sheet := func(b []byte) []byte { return b[u32(b[bytes.Index(b, []byte{0x85, 0, 8, 0})+4:]):] }
	if !bytes.HasPrefix(sheet(book), biff(biffBOF, 0, 6, 0x10, 0)) {
		t.Errorf("the sheet position is wrong: %x", book)
	}
	if signed, _ := summarySignature(g.cf, g.lim, false); signed {
		t.Error("the old signature is still there")
	}
	if _, err := g.Remove(); err != nil {
		t.Fatal(err)
	}
	if book, _ := g.cf.ReadFile("Workbook"); !bytes.Equal(book, workbook()) {
		t.Errorf("removing did not restore the workbook: %x", book)
	}
}

func TestWordSignatureVariable(t *testing.T) {
	// A FIB with 61 pairs, the last of which is StwUser ([MS-DOC] 2.5.1).
	fib := make([]byte, 34+2+2+61*8)
	binary.LittleEndian.PutUint16(fib[34:], 0) // no longs
	binary.LittleEndian.PutUint16(fib[36:], 61)
	text := func(s string) []byte {
		return append([]byte{byte(len(s)), 0}, wideBytes(s)...)
	}
	table := []byte{0xFF, 0xFF, 2, 0, 4, 0}
	table = append(append(table, text("Keep")...), 0, 0, 0, 0)
	table = append(append(table, text("Sign")...), 0, 0, 0, 0)
	table = append(append(table, text("yes")...), text("signature")...)
	binary.LittleEndian.PutUint32(fib[38+60*8+4:], uint32(len(table)))
	f := open(t, compound(t, map[string][]byte{"WordDocument": fib, "0Table": table}))
	if _, err := f.SetProject(sample()); err != nil {
		t.Fatal(err)
	}
	same(t, f, sample())
	if len(f.Project().Signatures) != 0 {
		t.Error("still signed")
	}
	b, _ := f.cf.ReadFile("0Table")
	if bytes.Contains(b, wideBytes("signature")) || !bytes.Contains(b, wideBytes("yes")) {
		t.Errorf("table %x", b)
	}
}

func pptFile(t testing.TB, extra ...[]byte) []byte {
	doc := pptAppend(nil, 0x000F, pptDocument, pptAppend(pptAppend(nil, 1, 0x03E9, make([]byte, 4)), 0, pptEndDocument, nil))
	offsets := []int{0}
	for _, e := range extra {
		offsets = append(offsets, len(doc))
		doc = append(doc, e...)
	}
	directory := len(doc)
	var entries []byte
	entries = binary.LittleEndian.AppendUint32(entries, 1|uint32(len(offsets))<<20)
	for _, at := range offsets {
		entries = binary.LittleEndian.AppendUint32(entries, uint32(at))
	}
	doc = pptAppend(doc, 0, pptPersistDirectory, entries)
	edit := make([]byte, 28)
	binary.LittleEndian.PutUint32(edit[12:], uint32(directory))
	binary.LittleEndian.PutUint32(edit[16:], 1)
	binary.LittleEndian.PutUint32(edit[20:], uint32(len(offsets)))
	at := len(doc)
	doc = pptAppend(doc, 0, pptUserEdit, edit)
	current := make([]byte, 20)
	binary.LittleEndian.PutUint32(current[8:], uint32(at))
	return compound(t, map[string][]byte{"PowerPoint Document": doc, "Current User": pptAppend(nil, 0, 0x0FF6, current)[:28]})
}

// current follows the newest edit as PowerPoint would.
func TestAddEditAndRemoveInPresentation(t *testing.T) {
	f := open(t, pptFile(t))
	if f.Project() != nil {
		t.Fatal("a project from nowhere")
	}
	if _, err := f.SetProject(sample()); err != nil {
		t.Fatal(err)
	}
	g := open(t, saved(t, f))
	same(t, g, sample())
	if len(g.ppt.info) != 1 || !g.ppt.isNamed(g.ppt.projects[g.ppt.active]) {
		t.Fatal("the document does not name the project")
	}
	p := g.Project()
	p.Module("Module1").Source = "Attribute VB_Name = \"Module1\"\r\n' second\r\n"
	if _, err := g.SetProject(p); err != nil {
		t.Fatal(err)
	}
	h := open(t, saved(t, g))
	same(t, h, p)
	// Only the new storage holds anything.
	full := 0
	for _, r := range h.ppt.top {
		if r.kind == pptStorage {
			if out, err := zipio.InflateZlib(h.ppt.doc[r.at+12:r.end], 1<<20); err == nil && len(out) > 0 {
				full++
			}
		}
	}
	if full != 1 {
		t.Errorf("%d storages hold a project", full)
	}
	if report, err := h.Remove(); err != nil || !report.HadProject {
		t.Fatal(report, err)
	}
	if i := open(t, saved(t, h)); i.Project() != nil || u32(i.ppt.doc[i.ppt.info[len(i.ppt.info)-1]+12:]) != 0 {
		t.Error("the project or its flag is still there")
	}
}

func FuzzDecompress(f *testing.F) {
	f.Add(Compress([]byte(strings.Repeat("Sub A()\r\nEnd Sub\r\n", 300))))
	f.Add([]byte{1, 0xFF, 0xBF, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		out, err := Decompress(b, 1<<16)
		if len(out) > 1<<16 {
			t.Fatal("over the bound")
		}
		if err == nil {
			if back, err := Decompress(Compress(out), 0); err != nil || !bytes.Equal(back, out) {
				t.Fatal("does not round-trip")
			}
		}
	})
}

// FuzzOpen reads, rewrites and strips whatever it is given.
func FuzzOpen(f *testing.F) {
	b, err := sample().Compound()
	if err != nil {
		f.Fatal(err)
	}
	var w bytes.Buffer
	b.WriteTo(&w)
	f.Add(w.Bytes())
	storage := pptAppend(nil, 1<<4, pptStorage, append([]byte{0, 0, 0, 0}, zipio.DeflateZlib(w.Bytes())...))
	f.Add(pptFile(f, storage))
	f.Add(compound(f, map[string][]byte{"Workbook": workbook(), "_VBA_PROJECT_CUR/PROJECT": []byte("ID=\"\"\r\n")}))
	f.Add(compound(f, map[string][]byte{"WordDocument": make([]byte, 600), "0Table": nil, "Macros/PROJECT": nil}))
	fib := make([]byte, 34+2+2+61*8)
	fib[2], fib[36] = 0xC1, 61
	fib[38+60*8+4] = 22
	variables := append([]byte{0xFF, 0xFF, 1, 0, 4, 0, 4, 0}, wideBytes("Sign")...)
	variables = append(variables, 0, 0, 0, 0, 1, 0, 's', 0)
	f.Add(compound(f, map[string][]byte{"WordDocument": fib, "0Table": variables, "Macros/PROJECT": nil}))
	limits := WithLimits(diag.Limits{MaxTotalSize: 1 << 22, MaxPartSize: 1 << 20, MaxRecords: 100})
	f.Fuzz(func(t *testing.T, b []byte) {
		file, err := OpenBytes(b, limits)
		if err != nil {
			return
		}
		if p := file.Project(); p != nil {
			file.SetProject(p)
		}
		file.Remove()
		if cf, err := ole.OpenBytes(b, ole.WithLimits(diag.Limits{MaxTotalSize: 1 << 22})); err == nil {
			FindStoredProject(cf, limits)
			StoreSignatures(cf, []StoredSignature{{LegacySignature, []byte("signature")}}, limits)
		}
	})
}
