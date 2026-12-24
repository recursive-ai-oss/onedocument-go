package markdown_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/markdown"
	"recursiveai.org/go/onedocument/markdown/mddoc"
)

const size = 400_000

func fill(piece string) string { return strings.Repeat(piece, size/len(piece)) }

func numbered(format func(i string) string) string {
	var b strings.Builder
	for i := 0; b.Len() < size; i++ {
		b.WriteString(format(strconv.Itoa(i)))
	}
	return b.String()
}

// hostile are sources on which a careless reader takes time or memory that
// grows with the square of their size.
var hostile = map[string]func() string{
	"brackets":       func() string { return fill("[") },
	"closers":        func() string { return fill("]") },
	"links":          func() string { return fill("[a](") },
	"destinations":   func() string { return fill("[a](<") },
	"titles":         func() string { return fill(`[a](b "`) },
	"parens":         func() string { return fill("[a](b (") },
	"images":         func() string { return fill("![") + fill("](u)") },
	"links-in-image": func() string { return fill("![") + fill("[a](u)") },
	"deep-images":    func() string { return strings.Repeat("![", 200) + fill("a") + fill("](u)") },
	"angles":         func() string { return fill("<") },
	"tags":           func() string { return fill("<a ") },
	"quoted-tags":    func() string { return `<a b="` + fill("<a ") },
	"comments":       func() string { return fill("a<!--") },
	"declarations":   func() string { return fill("a<?<!a<![CDATA[") },
	"autolinks":      func() string { return fill("<aa:") },
	"backticks":      func() string { return numbered(func(i string) string { return "a" + strings.Repeat("`", len(i)*7) }) },
	"ticks":          func() string { return fill("`a``") },
	"emphasis":       func() string { return fill("a_ ") + fill("*a ") },
	"deep-emphasis":  func() string { return fill("*a ") + fill("a* ") },
	"deep-strong":    func() string { return fill("**a ") + fill("a** ") },
	"mixed":          func() string { return fill("*a_ ~b ") + fill("c* d~~ ") },
	"entities":       func() string { return fill("&") },
	"www":            func() string { return fill("www.a.b*") },
	"urls":           func() string { return "http://a.b" + fill(")") },
	"mail":           func() string { return fill("a@") },
	"xmpp":           func() string { return fill("xmpp:a@b.c/") },
	"quotes":         func() string { return fill("> ") },
	"lists":          func() string { return fill("- ") },
	"deep-lines":     func() string { return fill(strings.Repeat("- ", 100) + "x\n") },
	"indented-list": func() string {
		return numbered(func(i string) string { return strings.Repeat(" ", min(len(i)*40, 200)) + "- a\n" })
	},
	"breaks":         func() string { return fill("- - ") + "x" },
	"lines":          func() string { return fill("a\n") },
	"delimiter-rows": func() string { return strings.Repeat("a|", 900) + "\n" + fill("|-\n") },
	"table": func() string {
		return strings.Repeat("|a", 999) + "|\n" + strings.Repeat("|-", 999) + "|\n" + fill("b\n")
	},
	"definitions": func() string { return numbered(func(i string) string { return "[" + i + "]: /u\n" }) },
	"open-title":  func() string { return "[a]: /u \"" + fill("\n[b]: /u \"") },
	"references":  func() string { return "[a]: /" + fill("u") + "\n\n" + fill("[a] ") },
	"footnotes":   func() string { return numbered(func(i string) string { return "[^" + i + "]\n\n[^" + i + "]: a\n\n" }) },
	"headings":    func() string { return fill("# a\n") },
	"pieces":      func() string { return fill("a<span></span>\n") },
	"html":        func() string { return "<div>\n" + fill("<b>a</b> ") },
}

// Reading takes time in proportion to the size. Each source here would take
// minutes were it not so.
func TestHostileInput(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	for name, source := range hostile {
		t.Run(name, func(t *testing.T) {
			s := []byte(source())
			start := time.Now()
			if _, err := markdown.Parse(s); err != nil {
				t.Fatal(err)
			}
			parsed := time.Since(start)
			if _, err := mddoc.Parse(s); err != nil {
				t.Log(err) // a limit
			}
			// Far above what a slow machine needs with the race detector on, and far
			// below what time growing with the square of the size would take.
			if took := time.Since(start); took > 90*time.Second {
				t.Errorf("%d bytes took %v", len(s), took)
			} else {
				t.Log(parsed, took-parsed)
			}
		})
	}
}

func FuzzParse(f *testing.F) {
	for _, source := range hostile {
		s := source()
		f.Add([]byte(s[:min(len(s), 200)]))
	}
	f.Add([]byte("---\ntitle: a\n---\n# a\n\n| b |\n|:-:|\n\n[^1]: c\n[^1] ~~d~~ - [x] e"))
	f.Fuzz(func(t *testing.T, source []byte) {
		if _, err := markdown.Parse(source); err != nil {
			return
		}
		if _, err := mddoc.Parse(source); err != nil {
			t.Log(err)
		}
	})
}
