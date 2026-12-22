package leak

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io"
	"regexp"
	"testing"

	"recursiveai.org/go/onedocument/diag"
)

func zipped(name string, data []byte) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	f, _ := z.Create(name)
	f.Write(data)
	z.Close()
	return b.Bytes()
}

var word = []Needle{{Literal: "Quillfeather"}}

func TestSearchForms(t *testing.T) {
	var gz bytes.Buffer
	g := gzip.NewWriter(&gz)
	io.WriteString(g, "Quillfeather")
	g.Close()
	for name, data := range map[string][]byte{
		"nested":   zipped("a.docx", zipped("x.xml", []byte("<a>Quillfeather</a>"))),
		"runs":     zipped("x.xml", []byte(`<p><r><t>Quill</t></r><r><t>feather</t></r></p>`)),
		"comment":  zipped("x.xml", []byte(`<a>Quill<!-- -->feather</a>`)),
		"base64":   []byte("xx UXVpbGxmZWF0aGVy xx"),
		"utf16":    Encodings("Quillfeather")[1],
		"gzip":     zipped("a.emz", gz.Bytes()),
		"pattern":  zipped("b.bin", []byte("\x00\x01Quillfeather\x00")),
		"filename": zipped("Quillfeather.xml", []byte("<a/>")),
	} {
		needles := word
		if name == "pattern" {
			needles = []Needle{{Pattern: regexp.MustCompile(`Q\w+r`)}}
		}
		if len(Search(data, needles, diag.Limits{}).Hits) == 0 {
			t.Error(name, "not found")
		}
	}
}

// The compression of macro source ([MS-OVBA] 2.4.1): three literals and a copy
// of them.
func TestMacroSource(t *testing.T) {
	out, _ := decompressVBA([]byte{1, 0x05, 0xB0, 0x08, 'a', 'b', 'c', 0x00, 0x20})
	if string(out) != "abcabc" {
		t.Fatalf("%q", out)
	}
}

func TestLimitsAreGaps(t *testing.T) {
	bomb := zipped("a.bin", make([]byte, 1<<20))
	for name, lim := range map[string]diag.Limits{"total": {MaxTotalSize: 1000}, "part": {MaxPartSize: 1000}} {
		if r := Search(bomb, word, lim); len(r.Gaps) == 0 {
			t.Error(name, "no gap")
		}
	}
	deep := []byte("<a/>")
	for range maxDepth + 2 {
		deep = zipped("a.zip", deep)
	}
	if r := Search(deep, word, diag.Limits{}); len(r.Gaps) == 0 {
		t.Error("depth: no gap")
	}
}

func FuzzSearch(f *testing.F) {
	f.Add(zipped("x.xml", []byte(`<p><r><t>Quill</t></r></p>`)))
	f.Add([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x05zTXta\x00\x00xx0000"))
	f.Add([]byte{0x1f, 0x8b, 0x08, 0x1c, 0, 0, 0, 0, 0, 0, 9, 0})
	f.Add([]byte{1, 0x05, 0xB0, 0x08, 'a', 'b', 'c', 0x00, 0x20})
	f.Add([]byte(`{\rtf1 \'51 UXVpbGw= =3D %51`))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<14 {
			t.Skip()
		}
		Search(data, word, diag.Limits{MaxTotalSize: 1 << 20, MaxPartSize: 1 << 18})
		decompressVBA(append([]byte{1}, data...))
	})
}
