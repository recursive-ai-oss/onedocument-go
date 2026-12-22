package odf_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/officecrypt"
)

const password = "test-password"

const ns = `xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" ` +
	`xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" xmlns:fo="urn:oasis:names:tc:opendocument:xmlns:xsl-fo-compatible:1.0"`

const content = `<office:document-content ` + ns + ` xmlns:x="urn:example" office:version="1.3"><office:body><office:text>` +
	`<text:p x:kept="yes">Hello</text:p><x:unknown/></office:text></office:body></office:document-content>`

const manifest = `<manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0" manifest:version="1.3">` +
	`<manifest:file-entry manifest:full-path="/" manifest:media-type="application/vnd.oasis.opendocument.text"/>` +
	`<manifest:file-entry manifest:full-path="content.xml" manifest:media-type="text/xml"/>`

// zipped builds a package of names and contents in turn.
func zipped(t testing.TB, files ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < len(files); i += 2 {
		h := &zip.FileHeader{Name: files[i], Method: zip.Deflate}
		if files[i] == "mimetype" {
			h.Method = zip.Store
		}
		w, err := z.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, files[i+1])
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func sample(t testing.TB, more string) []byte {
	return zipped(t, "mimetype", odf.MediaText, "content.xml", content, "META-INF/manifest.xml", manifest+more+`</manifest:manifest>`)
}

func open(t testing.TB, b []byte, opts ...odf.Option) *odf.Package {
	t.Helper()
	p, err := odf.OpenBytes(b, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func save(t testing.TB, p *odf.Package) []byte {
	t.Helper()
	var b bytes.Buffer
	if _, err := p.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func read(t testing.TB, p *odf.Package, name string) string {
	t.Helper()
	b, err := p.Read(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEditKeepsUnknown(t *testing.T) {
	p := open(t, sample(t, ""))
	if d := p.Defects(); len(d) != 0 {
		t.Fatalf("defects %v", d)
	}
	body, err := p.Body()
	if err != nil {
		t.Fatal(err)
	}
	if err := body.FirstElement().SetAttr(odf.NSText, "style-name", "P1"); err != nil {
		t.Fatal(err)
	}
	out := open(t, save(t, p))
	got := read(t, out, "content.xml")
	for _, want := range []string{`x:kept="yes"`, `<x:unknown/>`, `text:style-name="P1"`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s is missing from %s", want, got)
		}
	}
	if read(t, out, "META-INF/manifest.xml") != read(t, p, "META-INF/manifest.xml") {
		t.Error("the manifest changed")
	}
}

func TestManifestDefects(t *testing.T) {
	for _, c := range []struct {
		line, code string
		severity   diag.Severity
	}{
		{`<manifest:file-entry manifest:media-type="text/xml"/>`, "packaging.odf-manifest-entry", diag.Dropped},
		{`<manifest:file-entry manifest:full-path="gone.xml" manifest:media-type="text/xml"/>`, "packaging.odf-missing-file", diag.Repaired},
	} {
		d := open(t, sample(t, c.line)).Defects()
		if len(d) != 1 || d[0].Code != c.code || d[0].Severity != c.severity || d[0].Kind() != diag.KindPackaging {
			t.Errorf("%s: %v", c.code, d)
		}
	}
}

func TestLimits(t *testing.T) {
	file := sample(t, "")
	for name, l := range map[string]diag.Limits{
		"parts": {MaxParts: 2},
		"size":  {MaxPartSize: 100},
		"depth": {MaxXMLDepth: 2},
	} {
		p, err := odf.OpenBytes(file, odf.WithLimits(l))
		if err == nil {
			_, err = p.Body()
		}
		if !errors.Is(err, diag.ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestValues(t *testing.T) {
	for s, want := range map[string]float64{"1in": 72, "2.54cm": 72, "25.4mm": 72, "6pc": 72, "96px": 72, "3pt": 3} {
		if got, ok := odf.ParseLength(s); !ok || got < want-1e-9 || got > want+1e-9 {
			t.Errorf("%s: %v %v", s, got, ok)
		}
	}
	for _, s := range []string{"", "pt", "1", "1em", "NaNpt", "Infcm"} {
		if got, ok := odf.ParseLength(s); ok {
			t.Errorf("%q: %v", s, got)
		}
	}
	for _, s := range []string{"Heading 1", "a_b", "é<", "_20_"} {
		if got := odf.DecodeName(odf.EncodeName(s)); got != s {
			t.Errorf("%q: %q", s, got)
		}
	}
}

// Parents that loop, or go on for long, end.
func TestStyleChains(t *testing.T) {
	var styles strings.Builder
	style := func(name, parent string) {
		styles.WriteString(`<style:style style:name="` + name + `" style:family="paragraph" style:parent-style-name="` + parent + `"/>`)
	}
	style("self", "self")
	style("a", "b")
	style("b", "a")
	for i := range 1000 {
		style("c"+strings.Repeat("x", i), "c"+strings.Repeat("x", i+1))
	}
	p := open(t, []byte(`<office:document `+ns+` office:mimetype="`+odf.MediaText+`"><office:styles>`+styles.String()+
		`</office:styles><office:body><office:text/></office:body></office:document>`))
	set, err := p.Styles()
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]struct {
		n    int
		loop bool
	}{"self": {1, true}, "a": {2, true}, "c": {64, false}} {
		s, ok := set.Find("paragraph", name)
		if !ok {
			t.Fatal(name)
		}
		chain, loop := set.Chain(s)
		if len(chain) != want.n || loop != want.loop {
			t.Errorf("%s: %d %v", name, len(chain), loop)
		}
		if v, ok := set.Property(s, "text-properties", odf.NSFO, "color"); ok {
			t.Errorf("%s: %q", name, v)
		}
	}
}

func file(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../officecrypt/testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The two ways LibreOffice encrypts: entry by entry, and the whole package.
func TestEncrypted(t *testing.T) {
	for _, name := range []string{"aes.odt", "argon2.odt"} {
		t.Run(name, func(t *testing.T) {
			src := file(t, name)
			locked := open(t, src)
			if !locked.Encrypted() {
				t.Fatal("not seen as encrypted")
			}
			if _, err := locked.Body(); !errors.Is(err, diag.ErrPassword) {
				t.Fatalf("without a password: %v", err)
			}
			if err := locked.Set("a.bin", "", []byte("a")); !errors.Is(err, diag.ErrPassword) {
				t.Fatalf("adding without a password: %v", err)
			}
			if err := locked.RemoveEncryption(); !errors.Is(err, diag.ErrPassword) {
				t.Fatalf("removing without a password: %v", err)
			}
			if _, err := odf.OpenBytes(src, odf.WithPassword("wrong")); !errors.Is(err, diag.ErrPassword) {
				t.Fatalf("wrong password: %v", err)
			}

			p := open(t, src, odf.WithPassword(password))
			if got := open(t, save(t, p), odf.WithPassword(password)); !got.Encrypted() {
				t.Fatal("saved unchanged without encryption")
			}
			if _, err := p.WriteFlatTo(io.Discard); err == nil {
				t.Fatal("flat XML of an encrypted document")
			}
			body, err := p.Body()
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(body.Text(), "quick brown fox jumps") {
				t.Fatalf("text %.60q", body.Text())
			}

			// A change is saved encrypted again.
			if _, err := body.AppendXML(`<text:p xmlns:text="` + odf.NSText + `">added</text:p>`); err != nil {
				t.Fatal(err)
			}
			out := save(t, p)
			if bytes.Contains(out, []byte("added")) {
				t.Fatal("saved in the clear")
			}
			again := open(t, out, odf.WithPassword(password))
			if !again.Encrypted() || !strings.Contains(read(t, again, "content.xml"), "added") {
				t.Fatal("the change is lost or in the clear")
			}
			if d := again.Defects(); len(d) != 0 {
				t.Fatalf("defects %v", d)
			}

			if err := again.RemoveEncryption(); err != nil {
				t.Fatal(err)
			}
			plain := open(t, save(t, again))
			if plain.Encrypted() || !strings.Contains(read(t, plain, "content.xml"), "added") {
				t.Fatal("encryption not removed")
			}
		})
	}
}

func TestSetPassword(t *testing.T) {
	p := open(t, sample(t, ""))
	if err := p.SetPassword(""); !errors.Is(err, diag.ErrInvalid) {
		t.Fatalf("empty password: %v", err)
	}
	var out [2][]byte
	for i := range out {
		if err := p.SetPassword("pw", officecrypt.WithRandom(bytes.NewReader(make([]byte, 64)))); err != nil {
			t.Fatal(err)
		}
		out[i] = save(t, p)
	}
	if !bytes.Equal(out[0], out[1]) {
		t.Error("the same salts gave other bytes")
	}
	if !bytes.HasPrefix(out[0][30:], []byte("mimetype"+odf.MediaText)) {
		t.Error("mimetype is not first")
	}
	if got := read(t, open(t, out[0], odf.WithPassword("pw")), "content.xml"); got != content {
		t.Errorf("content %s", got)
	}
	flat := open(t, []byte(`<office:document `+ns+` office:mimetype="`+odf.MediaText+`"><office:body><office:text/></office:body></office:document>`))
	if err := flat.SetPassword("pw"); !errors.Is(err, diag.ErrInvalid) {
		t.Fatalf("flat: %v", err)
	}
}
