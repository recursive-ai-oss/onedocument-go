package wordml_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/xml2003/wordml"
)

func file(body string) []byte {
	return []byte(`<?xml version="1.0"?><w:wordDocument xmlns:w="http://schemas.microsoft.com/office/word/2003/wordml"` +
		` xmlns:v="urn:schemas-microsoft-com:vml" xmlns:aml="http://schemas.microsoft.com/aml/2001/core">` +
		`<w:body>` + body + `</w:body></w:wordDocument>`)
}

func saved(t *testing.T, d *document.Document) string {
	t.Helper()
	var b bytes.Buffer
	if _, err := d.Package().WriteFlatTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestLinksThatRunCodeAreDropped(t *testing.T) {
	for _, target := range []string{"javascript:alert(1)", " JaVa&#9;Script:alert(1)", "vbscript:x", "data:text/html,x"} {
		d, loss, err := wordml.ReadBytes(file(`<w:p><w:hlink w:dest="` + target + `"><w:r><w:t>go</w:t></w:r></w:hlink>` +
			`<w:r><w:pict><v:shape href="` + target + `" style="width:1pt"/></w:pict></w:r></w:p>`))
		if err != nil {
			t.Fatal(err)
		}
		out := strings.ToLower(saved(t, d))
		if strings.Contains(out, "script:") || strings.Contains(out, "data:text") {
			t.Errorf("%q is kept", target)
		}
		if got := loss.Losses(); len(got) != 1 || got[0].Code != "links" {
			t.Errorf("%q: losses %v", target, got)
		}
	}
}

// Names and text from the file stay where they are written.
func TestValuesAreEscaped(t *testing.T) {
	const odd = `"/><w:evil a="<&`
	const escaped = `&quot;/&gt;&lt;w:evil a=&quot;&lt;&amp;`
	name := strings.NewReplacer(`&`, "&amp;", `<`, "&lt;", `"`, "&quot;").Replace(odd)
	d, _, err := wordml.ReadBytes(file(`<w:p><w:pPr><w:pStyle w:val="` + name + `"/></w:pPr>` +
		`<aml:annotation aml:id="0" w:type="Word.Bookmark.Start" w:name="` + name + `"/>` +
		`<w:r><w:rPr><w:rFonts w:ascii="` + name + `"/></w:rPr><w:t>` + name + `</w:t></w:r></w:p>`))
	if err != nil {
		t.Fatal(err)
	}
	if out := saved(t, d); strings.Contains(out, "<w:evil") || !strings.Contains(out, escaped) && !strings.Contains(out, "&#34;") {
		t.Error("a value of the file became markup")
	}
}

func TestRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"another root": {[]byte(`<a/>`), diag.ErrFormat},
		"doctype":      {[]byte(`<!DOCTYPE a [<!ENTITY b "c">]><a/>`), diag.ErrFormat},
		"deep":         {file(strings.Repeat("<w:p>", 300) + strings.Repeat("</w:p>", 300)), diag.ErrLimit},
	} {
		if _, _, err := wordml.ReadBytes(c.data); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	r := bytes.NewReader(file(""))
	if _, _, err := wordml.Read(r, r.Size(), wordml.WithLimits(diag.Limits{MaxPartSize: 10})); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("MaxPartSize: %v", err)
	}
}

func TestDefectsHaveAPlace(t *testing.T) {
	log := diag.NewLog(0)
	if _, _, err := wordml.ReadBytes(file(`<w:p><w:pPr><w:ind w:left="wide"/></w:pPr></w:p>`), wordml.WithDefectLog(log)); err != nil {
		t.Fatal(err)
	}
	if d := log.Defects(); len(d) != 1 || d[0].Code != "xml2003.bad-value" || !d[0].Location.HasOffset {
		t.Errorf("defects %v", d)
	}
}

func FuzzReadBytes(f *testing.F) {
	f.Add(file(`<w:p><w:r><w:t>a</w:t></w:r></w:p>`))
	f.Add(file(`<w:tbl><w:tr><w:tc><w:tcPr><w:gridSpan w:val="99999999"/></w:tcPr></w:tc></w:tr></w:tbl>`))
	f.Add(file(`<w:p><aml:annotation aml:id="1" w:type="Word.Deletion"><aml:content><w:r><w:footnote><w:p/></w:footnote>` +
		`<w:pict><w:binData w:name="a">iVBORw0KGgo=</w:binData><v:shape><v:imagedata src="wordml://a"/></v:shape></w:pict>` +
		`</w:r></aml:content></aml:annotation></w:p><w:sectPr><w:hdr w:type="odd"><w:p/></w:hdr></w:sectPr>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		d, _, err := wordml.ReadBytes(data, wordml.WithLimits(diag.Limits{MaxPartSize: 1 << 16}))
		if err != nil {
			return
		}
		if _, err := d.ExtractText(); err != nil {
			t.Error(err)
		}
	})
}

// The character set of a font is one byte, so two digits, not the four of the
// other short numbers.
func TestFontCharsetKeepsTwoDigits(t *testing.T) {
	for in, want := range map[string]string{"00": "00", "a1": "A1", "2": "02"} {
		data := bytes.Replace(file(`<w:p/>`), []byte("<w:body>"),
			[]byte(`<w:fonts><w:font w:name="Tahoma"><w:charset w:val="`+in+`"/></w:font></w:fonts><w:body>`), 1)
		d, _, err := wordml.ReadBytes(data)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(saved(t, d), `<w:charset w:val="`+want+`"/>`) {
			t.Errorf("%q is not written as %q", in, want)
		}
	}
}
