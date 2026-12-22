package safeout

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onehtml"
)

var breakouts = []string{
	`</style><script>alert(1)</script>`, `"><img src=x onerror=alert(1)>`, `'><b>`, `\`, `\"; }</style>`,
	"a\nb\r\nc", "nul\x00here", "--><script>", "]]><script>", `<!--<script>`, "` onclick=x", `&lt;script&gt;`, "\u2028",
}

// shape lists the elements of a page with their attribute names.
func shape(t *testing.T, page string) []string {
	t.Helper()
	doc, err := onehtml.ParseBytes([]byte(page))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	var walk func(n onehtml.Node)
	walk = func(n onehtml.Node) {
		if n.Kind() == onehtml.ElementNode {
			names := map[string]bool{}
			for a := range n.Attrs() {
				names[a.Name()] = true
			}
			out = append(out, n.Name()+" "+strings.Join(slices.Sorted(maps.Keys(names)), ","))
		}
		if n.Kind() == onehtml.CommentNode {
			out = append(out, "comment")
		}
		for c := range n.Children() {
			walk(c)
		}
	}
	walk(doc.Root())
	return out
}

func TestNoBreakout(t *testing.T) {
	page := func(v string) string {
		return "<!DOCTYPE html><html><head><title>" + Text(v) + "</title><style>p{font-family:" + CSSString(v) +
			`}</style></head><body><p title="` + Attr(v) + `" style="` + Attr("font-family:"+CSSString(v)) + `">` +
			Text(v) + "</p></body></html>"
	}
	want := shape(t, page("plain"))
	for _, v := range breakouts {
		if got := shape(t, page(v)); !slices.Equal(got, want) {
			t.Errorf("%q gives %q, want %q", v, got, want)
		}
		if s := CSSString(v); strings.ContainsAny(s, "<>\n\r\x00") || strings.Count(s, `"`) != 2 {
			t.Errorf("CSSString(%q) = %q", v, s)
		}
	}
}
