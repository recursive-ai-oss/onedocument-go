package htmldoc_test

import (
	"archive/zip"
	"bytes"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/html"
	"recursiveai.org/go/onedocument/html/htmldoc"
	"recursiveai.org/go/onedocument/markdown"
	"recursiveai.org/go/onedocument/markdown/mddoc"
)

// targets returns the relationship parts of the document, where the addresses
// of its links are kept.
func targets(t *testing.T, f io.WriterTo) string {
	var b bytes.Buffer
	if _, err := f.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, part := range z.File {
		if strings.HasSuffix(part.Name, "document.xml.rels") {
			r, err := part.Open()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.Copy(&out, r); err != nil {
				t.Fatal(err)
			}
		}
	}
	return out.String()
}

// A link to a local file or another machine is kept only when asked for, by
// the readers of HTML and of Markdown and by their writers, and a script never.
func TestLocalLinks(t *testing.T) {
	for _, c := range []struct{ html, markdown, stored string }{
		{"file:///c:/a.docx", "file:///c:/a.docx", "file:///c:/a.docx"},
		{`\\host\share`, `\\\\host\\share`, "host"},
		{"//host/share", "//host/share", "//host/share"},
		{`c:\dir\a`, `c:\\dir\\a`, "dir"},
	} {
		page := []byte(`<p><a href="` + c.html + `">here</a></p><p><a href="javascript:alert(1)">no</a></p>`)
		source := []byte("[here](" + c.markdown + ") [no](javascript:alert(1))\n\n<a href=\"" + c.html + "\">raw</a>\n")
		for _, keep := range []bool{false, true} {
			var h []htmldoc.Option
			var m []mddoc.Option
			var write []html.Option
			var md []markdown.WriteOption
			if keep {
				h, m = append(h, htmldoc.KeepLocalLinks()), append(m, mddoc.KeepLocalLinks())
				write, md = append(write, html.KeepLocalLinks()), append(md, markdown.KeepLocalLinks())
			}
			fromHTML, err := htmldoc.Parse(page, h...)
			if err != nil {
				t.Fatal(err)
			}
			fromMarkdown, err := mddoc.Parse(source, m...)
			if err != nil {
				t.Fatal(err)
			}
			for name, got := range map[string]string{"HTML": targets(t, fromHTML.Document), "Markdown": targets(t, fromMarkdown.Document)} {
				if strings.Contains(got, c.stored) != keep || strings.Contains(got, "javascript") {
					t.Errorf("%s of %q, keep %v: %s", name, c.html, keep, got)
				}
			}
			if !keep {
				continue
			}
			for _, keepOut := range []bool{false, true} {
				var page, text bytes.Buffer
				var w []html.Option
				var x []markdown.WriteOption
				if keepOut {
					w, x = write, md
				}
				if _, err := htmldoc.Write(&page, fromHTML.Document, w...); err != nil {
					t.Fatal(err)
				}
				if _, err := mddoc.Write(&text, fromHTML.Document, x...); err != nil {
					t.Fatal(err)
				}
				if strings.Contains(page.String(), "<a href=") != keepOut || strings.Contains(text.String(), "[here](") != keepOut {
					t.Errorf("%q written, keep %v: %s %s", c.html, keepOut, page.String(), text.String())
				}
			}
		}
	}
}

const size = 300_000

func fill(piece string) string { return strings.Repeat(piece, size/len(piece)) }

// Reading takes time in proportion to the size. A source beyond a limit may be
// refused.
func TestHostileInput(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	names := func() string {
		var b strings.Builder
		for i := 0; b.Len() < size; i++ {
			b.WriteString(`<a href="#a` + strconv.Itoa(i) + `">a</a><a id="a">b</a>`)
		}
		return b.String()
	}
	for name, source := range map[string]string{
		"pieces":   fill("a<span></span>\n"),
		"breaks":   fill("a<br>"),
		"spans":    fill("<b>a</b><i>b</i>"),
		"deep":     fill("<div>"),
		"deep-b":   fill("<b>a"),
		"lists":    fill("<ul><li>a"),
		"items":    fill("<li>a"),
		"tables":   fill("<table><tr><td>"),
		"cells":    "<table><tr>" + fill("<td rowspan=1000 colspan=1000>a"),
		"rows":     "<table>" + fill("<tr><td>a"),
		"links":    names(),
		"headings": fill(`<h1 id="a">a</h1>`),
		"styles":   "<style>" + fill("a b{color:red}") + "</style>" + fill("<p>a"),
		"spaces":   "<p>" + fill(" ") + "a",
		"tags":     fill("<a "),
		"comments": fill("<!--"),
	} {
		start := time.Now()
		if _, err := htmldoc.ParseString(source); err != nil {
			t.Log(name, err)
		}
		// Far above what a slow machine needs with the race detector on, and far
		// below what time growing with the square of the size would take.
		if took := time.Since(start); took > 90*time.Second {
			t.Errorf("%s: %d bytes took %v", name, len(source), took)
		} else {
			t.Log(name, took)
		}
	}
}

func FuzzRead(f *testing.F) {
	for _, s := range []string{
		`<title>a</title><p style="color:red">b<br><a href="javascript:x">c</a>`,
		`<table><tr><th colspan=2>a<tr><td rowspan=9>b</table><ul><li><ol start=3><li>c</ul>`,
		`<pre>a</pre><blockquote><h2 id=x>b</h2></blockquote><a href=#x>c</a><img src="data:image/png;base64,iVBORw0KGgo=">`,
		"<script>x</script><div hidden>y</div><ruby>a<rt>b</ruby><sup>c</sup><hr>",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		read, err := htmldoc.Parse(data)
		if err != nil {
			return
		}
		if _, err := htmldoc.Write(io.Discard, read.Document); err != nil {
			t.Error(err)
		}
		if _, err := mddoc.Write(io.Discard, read.Document); err != nil {
			t.Error(err)
		}
	})
}
