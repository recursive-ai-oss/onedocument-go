package safeout

import "testing"

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"http://example.com/?a=1&b=2": "http://example.com/?a=1&b=2",
		"HTTPS://EXAMPLE.COM":         "HTTPS://EXAMPLE.COM",
		"  mailto:a@example.com \n":   "mailto:a@example.com",
		"ht\ttp://example.com":        "http://example.com",
		"#spot":                       "#spot",
		"page.html?x=a:b":             "page.html?x=a:b",
		"/root/page":                  "/root/page",
		`..\a.docx`:                   `..\a.docx`,
	} {
		if got, ok := Clean(in); !ok || got != want {
			t.Errorf("Clean(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{
		"", "   ", "javascript:alert(1)", "JaVaScRiPt:alert(1)", " \x01javascript:alert(1)", "java\tscript:alert(1)",
		"java\r\nscript:alert(1)", "java script:alert(1)", "java\x00script:alert(1)", "javascript :alert(1)",
		"javascript&#58;alert(1)", "javascript&colon;alert(1)", "&#106;avascript:alert(1)", "vbscript:x",
		"data:text/html,x", "file:///etc/passwd", "cid:part", "//example.com/x", `\\server\share`, `/\host`,
		"c:\\x", "c:x", "C%3A/x", "%5C%5Chost\\x", "%5c%5chost", "%2F%2Fhost/x", `\dir\a`, "%5Cdir", "httpſ://example.com", "ｊavascript:x",
	} {
		if got, ok := Clean(in); ok {
			t.Errorf("Clean(%q) = %q, allowed", in, got)
		}
	}
}

func TestLinkKeepLocal(t *testing.T) {
	for _, in := range []string{"file:///etc/passwd", `\\server\share\a b.docx`, "//example.com/x", `c:\x`, `\dir\a`, "%5C%5Chost%5Cx"} {
		if got, ok := Link(in, true); !ok || got != in {
			t.Errorf("Link(%q, true) = %q, %v", in, got, ok)
		}
	}
	for _, in := range []string{"javascript:alert(1)", "data:text/html,x", "vbscript:x", " JAVA\tSCRIPT:x", `javascript:\\x`, "cid:x"} {
		if got, ok := Link(in, true); ok {
			t.Errorf("Link(%q, true) = %q, allowed", in, got)
		}
	}
}
