package mddoc_test

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/markdown/mddoc"
)

func part(t *testing.T, source, name string) string {
	file, err := mddoc.Parse([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := file.Document.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	r, err := z.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The target of a relationship is a URI: what a URI cannot hold is encoded.
func TestLinkTargets(t *testing.T) {
	rels := part(t, "[a](<https://[::1]/?q=]( x>) [](./target.md)", "word/_rels/document.xml.rels")
	for _, want := range []string{`Target="https://[::1]/?q=%5D(%20x"`, `Target="./target.md"`} {
		if !strings.Contains(rels, want) {
			t.Errorf("no %s in %s", want, rels)
		}
	}
}

func TestCodeLinesAreParagraphs(t *testing.T) {
	body := part(t, "```\na\n\nb\n```\n", "word/document.xml")
	if got := strings.Count(body, `w:val="SourceCode"`); got != 3 {
		t.Errorf("%d paragraphs of code: %s", got, body)
	}
}
