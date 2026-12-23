package htmlwrite_test

import (
	"bytes"
	"strings"
	"testing"

	"recursiveai.org/go/onehtml"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/flow"
	"recursiveai.org/go/onedocument/internal/flowtest"
	"recursiveai.org/go/onedocument/internal/htmlwrite"
	"recursiveai.org/go/onedocument/internal/safeout"
)

func write(t testing.TB, d *flow.Document, c htmlwrite.Config) []byte {
	var out bytes.Buffer
	if err := htmlwrite.Write(&out, d, c, &diag.LossReport{}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

var elements = words("html head meta title style body p h1 h2 h3 h4 h5 h6 a span strong em u s sup sub ruby rt br img " +
	"ul ol li table colgroup col thead tbody tr th td blockquote pre code hr div section aside")

var attributes = words("lang charset name content class dir style href title id role src alt width height colspan " +
	"rowspan start type value hidden")

func words(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// live parses a page as a browser does and returns what in it could run, fetch
// or lead somewhere it must not, and what is not of the writer's making.
func live(t testing.TB, page []byte) (found []string) {
	doc, err := onehtml.ParseBytes(page)
	if err != nil {
		t.Fatal(err)
	}
	for n := range doc.Root().Descendants() {
		if !n.IsElement() {
			continue
		}
		name := strings.ToLower(string(n.AppendOuterHTML(nil)))
		name = name[1:max(1, strings.IndexAny(name, " />"))]
		if !elements[name] {
			found = append(found, "element "+name)
		}
		if name == "style" {
			found = append(found, liveStyle(n.InnerHTML())...)
		}
		for a := range n.Attrs() {
			v := a.Value()
			switch {
			case !attributes[a.Name()]:
				found = append(found, "attribute "+a.Name())
			case a.Name() == "href":
				if _, ok := safeout.Clean(v); !ok && !strings.HasPrefix(v, "#") {
					found = append(found, "link to "+v)
				}
			case a.Name() == "src" && !strings.HasPrefix(v, "data:image/png;base64,"):
				found = append(found, "source "+v)
			case a.Name() == "style":
				found = append(found, liveStyle(v)...)
			}
		}
	}
	return found
}

// liveStyle looks for a function or a rule outside the quoted strings.
func liveStyle(css string) []string {
	var bare strings.Builder
	for i, quoted := 0, false; i < len(css); i++ {
		switch c := css[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case !quoted:
			bare.WriteByte(c)
		}
	}
	s := strings.ReplaceAll(strings.ToLower(bare.String()), "counter(note)", "")
	if strings.ContainsAny(s, "(@\\<") {
		return []string{"style " + css}
	}
	return nil
}

func TestNothingLive(t *testing.T) {
	for i, v := range flowtest.Values {
		for _, w := range []string{v, flowtest.Values[(i+1)%len(flowtest.Values)]} {
			for _, fragment := range []bool{false, true} {
				out := write(t, flowtest.Document(v, w), htmlwrite.Config{Fragment: fragment})
				if found := live(t, out); found != nil {
					t.Fatalf("values %q, %q: %q\n%s", v, w, found, out)
				}
			}
		}
	}
}

func TestLocalLinks(t *testing.T) {
	for _, target := range []string{"file:///c:/a.docx", `\\host\share\a.docx`, "//host/x", `c:\x`} {
		d := &flow.Document{Blocks: []*flow.Block{{Kind: flow.Paragraph, Inlines: []*flow.Inline{
			{Kind: flow.Text, Text: "here", Link: &flow.Link{URL: target}}}}}}
		if out := write(t, d, htmlwrite.Config{}); bytes.Contains(out, []byte("<a ")) {
			t.Errorf("%q by default: %s", target, out)
		}
		if out := write(t, d, htmlwrite.Config{LocalLinks: true}); !bytes.Contains(out, []byte(`<a href="`)) {
			t.Errorf("%q kept: %s", target, out)
		}
	}
}

func FuzzNothingLive(f *testing.F) {
	for i, v := range flowtest.Values {
		f.Add(v, flowtest.Values[(i+7)%len(flowtest.Values)])
	}
	f.Fuzz(func(t *testing.T, v, w string) {
		if len(v)+len(w) > 200 {
			return
		}
		if found := live(t, write(t, flowtest.Document(v, w), htmlwrite.Config{})); found != nil {
			t.Fatalf("%q", found)
		}
	})
}
