package markdown

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// render prints a tree in the shape the examples of the specifications take.
func render(b *strings.Builder, n *Node, tight bool) {
	renderAs(b, n, tight, false)
}

// renderAs filters the raw HTML that GFM disallows where filter is set.
func renderAs(b *strings.Builder, n *Node, tight, filter bool) {
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace
	cr := func() {
		if s := b.String(); s != "" && !strings.HasSuffix(s, "\n") {
			b.WriteByte('\n')
		}
	}
	kids := func(tight bool) {
		for c := range n.Children() {
			renderAs(b, c, tight, filter)
		}
	}
	wrap := func(tag string) {
		b.WriteString("<" + tag + ">")
		kids(tight)
		b.WriteString("</" + tag + ">")
	}
	filtered := func(s string) string {
		if !filter {
			return s
		}
		return disallowed.ReplaceAllString(s, "&lt;$1")
	}
	switch n.Kind {
	case Document:
		kids(false)
	case Paragraph:
		if tight {
			kids(false)
			return
		}
		cr()
		wrap("p")
		cr()
	case Heading:
		cr()
		wrap("h" + strconv.Itoa(n.Level))
		cr()
	case ThematicBreak:
		cr()
		b.WriteString("<hr />\n")
	case BlockQuote:
		cr()
		b.WriteString("<blockquote>\n")
		kids(false)
		cr()
		b.WriteString("</blockquote>\n")
	case List:
		cr()
		tag := "ul"
		if n.Ordered {
			tag = "ol"
		}
		b.WriteString("<" + tag)
		if n.Ordered && n.Start != 1 {
			b.WriteString(` start="` + strconv.Itoa(n.Start) + `"`)
		}
		b.WriteString(">\n")
		kids(n.Tight)
		cr()
		b.WriteString("</" + tag + ">\n")
	case ListItem:
		cr()
		b.WriteString("<li>")
		switch n.Task {
		case Unchecked:
			b.WriteString(`<input disabled="" type="checkbox"> `)
		case Checked:
			b.WriteString(`<input checked="" disabled="" type="checkbox"> `)
		}
		kids(tight)
		b.WriteString("</li>\n")
	case CodeBlock:
		cr()
		b.WriteString("<pre><code")
		if f := strings.Fields(n.Info); len(f) > 0 {
			b.WriteString(` class="language-` + esc(f[0]) + `"`)
		}
		b.WriteString(">" + esc(n.Literal) + "</code></pre>\n")
	case HTMLBlock:
		cr()
		b.WriteString(filtered(n.Literal))
		cr()
	case Table:
		cr()
		b.WriteString("<table>\n")
		rows := 0
		for r := range n.Children() {
			tag := "td"
			if r.Header {
				tag = "th"
				b.WriteString("<thead>\n")
			} else {
				if rows == 0 {
					b.WriteString("<tbody>\n")
				}
				rows++
			}
			b.WriteString("<tr>\n")
			i := 0
			for c := range r.Children() {
				b.WriteString("<" + tag + []string{"", ` align="left"`, ` align="center"`, ` align="right"`}[n.Align[i]] + ">")
				for x := range c.Children() {
					renderAs(b, x, false, filter)
				}
				b.WriteString("</" + tag + ">\n")
				i++
			}
			b.WriteString("</tr>\n")
			if r.Header {
				b.WriteString("</thead>\n")
			}
		}
		if rows > 0 {
			b.WriteString("</tbody>\n")
		}
		b.WriteString("</table>\n")
	case Text:
		b.WriteString(esc(n.Literal))
	case SoftBreak:
		b.WriteString("\n")
	case HardBreak:
		b.WriteString("<br />\n")
	case Code:
		b.WriteString("<code>" + esc(n.Literal) + "</code>")
	case Emphasis:
		wrap("em")
	case Strong:
		wrap("strong")
	case Strikethrough:
		wrap("del")
	case RawHTML:
		b.WriteString(filtered(n.Literal))
	case Link:
		b.WriteString(`<a href="` + esc(encode(n.Destination)) + `"`)
		if n.Title != "" {
			b.WriteString(` title="` + esc(n.Title) + `"`)
		}
		b.WriteString(">")
		kids(tight)
		b.WriteString("</a>")
	case Image:
		var alt strings.Builder
		plain(&alt, n)
		b.WriteString(`<img src="` + esc(encode(n.Destination)) + `" alt="` + esc(alt.String()) + `"`)
		if n.Title != "" {
			b.WriteString(` title="` + esc(n.Title) + `"`)
		}
		b.WriteString(" />")
	}
}

var disallowed = regexp.MustCompile(`(?i)<(/?(?:title|textarea|style|xmp|iframe|noembed|noframes|script|plaintext))`)

func plain(b *strings.Builder, n *Node) {
	for c := range n.Children() {
		switch c.Kind {
		case Text, Code:
			b.WriteString(c.Literal)
		case SoftBreak, HardBreak:
			b.WriteByte('\n')
		default:
			plain(b, c)
		}
	}
}

func encode(s string) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if alphanumeric(c) || strings.IndexByte("-_.+!*'(),%#@?=;:/&$~", c) >= 0 {
			b.WriteByte(c)
		} else {
			const hex = "0123456789ABCDEF"
			b.Write([]byte{'%', hex[c>>4], hex[c&15]})
		}
	}
	return b.String()
}

// TestSpecification runs the examples of spec.json, as published at
// https://spec.commonmark.org/0.31.2/spec.json, from the directory that
// ONEDOCUMENT_SPEC_DIR names. The text is not kept here.
func TestSpecification(t *testing.T) {
	dir := os.Getenv("ONEDOCUMENT_SPEC_DIR")
	if dir == "" {
		t.Skip("ONEDOCUMENT_SPEC_DIR is not set")
	}
	data, err := os.ReadFile(filepath.Join(dir, "spec.json"))
	if err != nil {
		t.Skip(err)
	}
	var examples []struct {
		Markdown, HTML, Section string
		Example                 int
	}
	if err := json.Unmarshal(data, &examples); err != nil {
		t.Fatal(err)
	}
	between := regexp.MustCompile(`>\s+<`)
	norm := func(s string) string { return strings.TrimSpace(between.ReplaceAllString(s, "><")) }
	failed := 0
	for _, e := range examples {
		opts := []Option{NoFrontMatter()}
		if !strings.Contains(e.Section, "extension") {
			opts = []Option{CommonMarkOnly()}
		}
		f, err := Parse([]byte(e.Markdown), opts...)
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		renderAs(&b, f.Root, false, strings.Contains(e.Section, "extension"))
		if norm(b.String()) != norm(e.HTML) {
			if failed++; failed <= 25 {
				t.Errorf("%s %d: %q\n got %q\nwant %q", e.Section, e.Example, e.Markdown, b.String(), e.HTML)
			}
		}
	}
	if failed > 0 {
		t.Errorf("%d of %d examples differ", failed, len(examples))
	}
}
