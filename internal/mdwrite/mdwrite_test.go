package mdwrite_test

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/flow"
	"recursiveai.org/go/onedocument/internal/flowtest"
	"recursiveai.org/go/onedocument/internal/mdwrite"
	"recursiveai.org/go/onedocument/internal/safeout"
	"recursiveai.org/go/onedocument/markdown"
)

func write(t testing.TB, d *flow.Document, c mdwrite.Config) string {
	var out bytes.Buffer
	if err := mdwrite.Write(&out, d, c, &diag.LossReport{}); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// live returns what in source would run or lead somewhere it must not, read
// with the extensions and as CommonMark alone, which takes the definition of a
// footnote for that of a link.
func live(t testing.TB, source string, local bool) (found []string) {
	for _, opts := range [][]markdown.Option{nil, {markdown.CommonMarkOnly()}} {
		f, err := markdown.Parse([]byte(source), opts...)
		if err != nil {
			t.Fatal(err)
		}
		stack := []*markdown.Node{f.Root}
		for len(stack) > 0 {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			switch n.Kind {
			case markdown.RawHTML, markdown.HTMLBlock:
				// The writer's own separator is the one comment allowed.
				if strings.TrimSpace(strings.ReplaceAll(n.Literal, "<!-- -->", "")) != "" {
					found = append(found, "raw HTML "+n.Literal)
				}
			case markdown.Link, markdown.Image:
				_, ok := safeout.Link(n.Destination, local)
				// GFM makes a link of an XMPP address in plain text.
				// A zero width space makes a relative address.
				if !ok && !strings.HasPrefix(n.Destination, "\u200b") && !(n.Autolink && strings.HasPrefix(n.Destination, "xmpp:")) && n.Destination != "" {
					found = append(found, "link to "+n.Destination)
				}
			}
			for c := range n.Children() {
				stack = append(stack, c)
			}
		}
	}
	return found
}

func TestNothingLive(t *testing.T) {
	for i, v := range flowtest.Values {
		for _, w := range []string{v, flowtest.Values[(i+1)%len(flowtest.Values)], "`"} {
			out := write(t, flowtest.Document(v, w), mdwrite.Config{})
			if found := live(t, out, false); found != nil {
				t.Fatalf("values %q, %q: %q\n%s", v, w, found, out)
			}
		}
	}
}

// What a paragraph says is what the written Markdown says.
func TestTextStaysText(t *testing.T) {
	for _, v := range flowtest.Values {
		if strings.ContainsAny(v, "\n\r\u2028") {
			continue
		}
		d := &flow.Document{Blocks: []*flow.Block{{Kind: flow.Paragraph, Inlines: []*flow.Inline{{Kind: flow.Text, Text: v}}}}}
		out := write(t, d, mdwrite.Config{})
		f, err := markdown.Parse([]byte(out))
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		var walk func(n *markdown.Node)
		walk = func(n *markdown.Node) {
			if n.Kind == markdown.Text {
				b.WriteString(n.Literal)
			}
			for c := range n.Children() {
				walk(c)
			}
		}
		walk(f.Root)
		if got := b.String(); strings.TrimSpace(got) != strings.TrimSpace(v) {
			t.Errorf("%q written as %q reads %q", v, out, got)
		}
	}
}

func TestLocalLinks(t *testing.T) {
	for _, target := range []string{"file:///c:/a.docx", `\\host\share\a.docx`, "//host/x", `c:\x`} {
		d := &flow.Document{Blocks: []*flow.Block{{Kind: flow.Paragraph, Inlines: []*flow.Inline{
			{Kind: flow.Text, Text: "here", Link: &flow.Link{URL: target}}}}}}
		if out := write(t, d, mdwrite.Config{}); out != "here\n" {
			t.Errorf("%q by default: %q", target, out)
		}
		if out := write(t, d, mdwrite.Config{LocalLinks: true}); !strings.HasPrefix(out, "[here](") {
			t.Errorf("%q kept: %q", target, out)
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
		out := write(t, flowtest.Document(v, w), mdwrite.Config{})
		if found := live(t, out, false); found != nil {
			t.Fatalf("%q\n%s", found, out)
		}
	})
}

var escapes = regexp.MustCompile(`\\[^\[\](]`)

// No reader of TeX math finds a formula in text: every dollar sign is escaped,
// and neither "\(" nor "\]" is written.
func TestNoMath(t *testing.T) {
	for _, v := range append([]string{"$a$", "$$a$$", `\(a\)`, `\[a\]`, "[a]", `\$a$`, "$`a`$"}, flowtest.Values...) {
		text := &flow.Inline{Kind: flow.Text, Text: v}
		linked := &flow.Inline{Kind: flow.Text, Text: v, Link: &flow.Link{URL: "http://example.com/", Title: v}}
		p := func(in ...*flow.Inline) *flow.Block { return &flow.Block{Kind: flow.Paragraph, Inlines: in} }
		heading := p(text)
		heading.Heading = 1
		d := &flow.Document{Title: v, Blocks: []*flow.Block{p(text), heading, p(linked),
			p(&flow.Inline{Kind: flow.Math, Text: v}), p(&flow.Inline{Kind: flow.Picture, Image: &flow.Image{Alt: v}}),
			{Kind: flow.Table, Table: &flow.Grid{Rows: []*flow.Row{{Cells: []*flow.Cell{{Blocks: []*flow.Block{p(text)}}}}}}}}}
		out := write(t, d, mdwrite.Config{})
		rest := escapes.ReplaceAllString(out, "")
		if strings.Contains(rest, "$") || strings.Contains(rest, `\(`) || strings.Contains(rest, `\]`) {
			t.Errorf("%q: math in %q", v, out)
		}
	}
}
