package safeout

import (
	"strconv"
	"strings"
)

// Schemes a written link may have. Everything else, scripts and data included,
// is left out.
var schemes = map[string]bool{"http": true, "https": true, "mailto": true, "ftp": true, "ftps": true, "tel": true}

// Clean is [Link] without local targets.
func Clean(target string) (string, bool) { return Link(target, false) }

// Link returns the form of a link target that may be written, and whether
// there is one. The target is the address itself, with no markup escaping.
//
// Spaces and control characters at either end are removed, and tabs and line
// breaks anywhere, as browsers do (WHATWG URL Standard, basic URL parser).
// Then either the target has an allowed scheme, compared without regard to
// case, or it has no scheme at all: a fragment, a query or a relative path.
// Anything before the first "/", "?" or "#" that could be read as a scheme
// after another round of decoding is refused.
//
// A target that names a file of this computer or of another one is kept only
// with keepLocal: the file scheme, a drive path ("c:\x"), a network path
// ("//host", "\\host\share", percent-encoded or not) and a path written with
// backslashes.
func Link(target string, keepLocal bool) (string, bool) {
	target = strings.TrimFunc(target, func(r rune) bool { return r <= ' ' })
	target = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, target)
	if target == "" {
		return "", false
	}
	for _, r := range target {
		if r < ' ' || r >= 0x7f && r <= 0x9f {
			return "", false
		}
	}
	if Local(target) {
		if keepLocal {
			return target, true
		}
		return "", false
	}
	if i := strings.IndexByte(target, ':'); i >= 0 {
		if j := strings.IndexAny(target, "/?#"); j < 0 || i < j {
			return target, schemes[lowerASCII(target[:i])]
		}
	}
	head := target
	if j := strings.IndexAny(target, "/?#"); j >= 0 {
		head = target[:j]
	}
	if strings.Contains(head, "&") {
		return "", false
	}
	return target, true
}

// Local reports a target that names a file of this computer or of another one,
// whatever a browser or an application would make of it (RFC 8089).
func Local(target string) bool {
	// The start of the target as it reads once percent-decoded.
	var b []byte
	for i := 0; i < len(target) && len(b) < 8; i++ {
		c := target[i]
		if c == '%' && i+2 < len(target) {
			if v, err := strconv.ParseUint(target[i+1:i+3], 16, 8); err == nil {
				c, i = byte(v), i+2
			}
		}
		b = append(b, c)
	}
	start := lowerASCII(string(b))
	slash := func(c byte) bool { return c == '/' || c == '\\' }
	// A leading backslash is the root of a drive, or of the network.
	if start != "" && start[0] == '\\' {
		return true
	}
	if strings.HasPrefix(start, "file:") || len(start) > 1 && slash(start[0]) && slash(start[1]) {
		return true
	}
	return len(start) > 1 && start[1] == ':' && start[0] >= 'a' && start[0] <= 'z'
}

// lowerASCII folds ASCII letters only: a scheme is ASCII, and folding the
// whole of Unicode would turn other letters into ASCII ones.
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
