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
		"c:\\x", "httpſ://example.com", "ｊavascript:x",
	} {
		if got, ok := Clean(in); ok {
			t.Errorf("Clean(%q) = %q, allowed", in, got)
		}
	}
}
