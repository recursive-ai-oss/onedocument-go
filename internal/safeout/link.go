package safeout

import "strings"

// Schemes a written link may have. Everything else, scripts and data included,
// is left out.
var schemes = map[string]bool{"http": true, "https": true, "mailto": true, "ftp": true, "ftps": true, "tel": true}

// Clean returns the form of a link target that may be written, and whether
// there is one. The target is the address itself, with no markup escaping.
//
// Spaces and control characters at either end are removed, and tabs and line
// breaks anywhere, as browsers do (WHATWG URL Standard, basic URL parser).
// Then either the target has an allowed scheme, compared without regard to
// case, or it has no scheme at all: a fragment, a query or a relative path.
// Network paths ("//host", or with backslashes) are refused, and so is
// anything before the first "/", "?" or "#" that could be read as a scheme
// after another round of decoding.
func Clean(target string) (string, bool) {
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
	if i := strings.IndexByte(target, ':'); i >= 0 {
		if j := strings.IndexAny(target, "/?#"); j < 0 || i < j {
			return target, schemes[lowerASCII(target[:i])]
		}
	}
	head := target
	if j := strings.IndexAny(target, "/?#"); j >= 0 {
		head = target[:j]
	}
	if strings.ContainsAny(head, "&\\") {
		return "", false
	}
	if len(target) > 1 && (target[0] == '/' || target[0] == '\\') && (target[1] == '/' || target[1] == '\\') {
		return "", false
	}
	return target, true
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
