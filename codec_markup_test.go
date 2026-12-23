package onedocument_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/format"
)

// HTML is told by its content and Markdown by its name; both are read as
// documents and written from a model of any kind.
func TestHTMLAndMarkdown(t *testing.T) {
	dir, remove := folder()
	defer remove()
	if err := files(dir); err != nil {
		t.Fatal(err)
	}
	at := func(name string) string { return filepath.Join(dir, name) }
	for name, source := range map[string]string{
		"a.md": "# hello\n\nworld\n", "b.md": "a,b\n1,2\n", "c.md": "<p>hello</p>\n", "a.html": "<h1>hello</h1>",
	} {
		if err := os.WriteFile(at(name), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
		f, err := onedocument.Open(at(name))
		if err != nil {
			t.Fatal(name, err)
		}
		want := format.Markdown
		if strings.HasSuffix(name, ".html") {
			want = format.HTML
		}
		if f.Format() != want || f.Kind() != format.Document || f.Document() == nil {
			t.Error(name, f.Format(), f.Kind())
		}
		f.Close()
		if _, err := onedocument.Convert(at(name), at(name+".docx")); err != nil {
			t.Error(name, err)
		}
	}
	for _, from := range []string{"a.docx", "a.xlsx", "a.pptx"} {
		for _, to := range []string{".md", ".html"} {
			if _, err := onedocument.Convert(at(from), at(from+to)); err != nil {
				t.Error(from, to, err)
			}
		}
	}
	if text := string(read(t, at("a.xlsx.md"))); !strings.Contains(text, "| hello |") {
		t.Error(text)
	}
}
