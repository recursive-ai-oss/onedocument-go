package opc

import (
	"strings"
	"unicode/utf8"
)

const (
	contentTypesName = "/[Content_Types].xml"

	relationshipsType  = "application/vnd.openxmlformats-package.relationships+xml"
	officeDocumentType = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument"
)

// key folds the ASCII case of a part name (ECMA-376 Part 2, 6.2.2.3).
func key(name string) string {
	for i := 0; i < len(name); i++ {
		if c := name[i]; c >= 'A' && c <= 'Z' {
			b := []byte(name)
			for ; i < len(b); i++ {
				if c := b[i]; c >= 'A' && c <= 'Z' {
					b[i] = c + 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return name
}

func unhex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// escaped returns the byte of the percent-escape at s[i:], or -1.
func escaped(s string, i int) int {
	if i+2 >= len(s) || s[i] != '%' {
		return -1
	}
	h, l := unhex(s[i+1]), unhex(s[i+2])
	if h < 0 || l < 0 {
		return -1
	}
	return h<<4 | l
}

func unreserved(c int) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~'
}

// encodedUnreserved reports whether name percent-encodes an unreserved
// character, which a part name may not (ECMA-376 Part 2, 6.2.2.2).
func encodedUnreserved(name string) bool {
	for i := range len(name) {
		if unreserved(escaped(name, i)) {
			return true
		}
	}
	return false
}

// normalize decodes the percent-escapes a part name should not have: those of
// unreserved characters and of non-ASCII text (ECMA-376 Part 2, 6.2.2.2 and
// 7.3.5).
func normalize(name string) string {
	if !strings.Contains(name, "%") {
		return name
	}
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := escaped(name, i)
		switch {
		case unreserved(c):
			b.WriteByte(byte(c))
			i += 2
		case c >= 0x80:
			var seq []byte
			for j := i; escaped(name, j) >= 0x80 && len(seq) < utf8.UTFMax; j += 3 {
				seq = append(seq, byte(escaped(name, j)))
			}
			r, n := utf8.DecodeRune(seq)
			if r == utf8.RuneError && n <= 1 {
				b.WriteByte('%')
				continue
			}
			b.WriteRune(r)
			i += 3*n - 1
		default:
			b.WriteByte(name[i])
		}
	}
	return b.String()
}

// itemName is the zip entry name of a new part (ECMA-376 Part 2, 7.3.4).
func itemName(name string) string {
	name = strings.TrimPrefix(name, "/")
	const digits = "0123456789ABCDEF"
	b := make([]byte, 0, len(name))
	for i := 0; i < len(name); i++ {
		if c := name[i]; c < 0x80 {
			b = append(b, c)
		} else {
			b = append(b, '%', digits[c>>4], digits[c&15])
		}
	}
	return string(b)
}

// ValidName reports whether name can name a part (ECMA-376 Part 2, 6.2.2). A
// percent-encoded unreserved character, slash or backslash is not allowed.
func ValidName(name string) bool {
	if len(name) < 2 || name[0] != '/' || len(name) > 0xFFFF || !utf8.ValidString(name) {
		return false
	}
	for segment := range strings.SplitSeq(name[1:], "/") {
		if segment == "" || strings.HasSuffix(segment, ".") {
			return false
		}
		for i := 0; i < len(segment); i++ {
			switch c := segment[i]; {
			case c < 0x20 || c == 0x7F || c == '\\' || c == '?' || c == '#' || c == '[' || c == ']':
				return false
			case c == '%':
				if e := escaped(segment, i); e < 0 || e == '/' || e == '\\' || unreserved(e) {
					return false
				}
			}
		}
	}
	return true
}

// isPiece reports whether the name is a piece of an interleaved part
// (ECMA-376 Part 2, 7.2.4): ".../[0].piece" or ".../[2].last.piece".
func isPiece(name string) bool {
	k := key(name)
	i := strings.LastIndex(k, "/[")
	if i < 0 {
		return false
	}
	num, ok := strings.CutSuffix(k[i+2:], "].piece")
	if !ok {
		num, ok = strings.CutSuffix(k[i+2:], "].last.piece")
	}
	return ok && num != "" && strings.Trim(num, "0123456789") == ""
}

// relationshipsOwner returns the part name whose relationships are stored in
// the part name, "" for those of the package.
func relationshipsOwner(name string) (string, bool) {
	k := key(name)
	if !strings.HasSuffix(k, ".rels") {
		return "", false
	}
	slash := strings.LastIndexByte(k, '/')
	dir, ok := strings.CutSuffix(k[:slash+1], "/_rels/")
	if !ok {
		return "", false
	}
	base := name[slash+1 : len(name)-len(".rels")]
	switch {
	case base != "":
		return name[:len(dir)+1] + base, true
	case dir == "":
		return "", true
	}
	return "", false
}

func relationshipsName(owner string) string {
	if owner == "" {
		return "/_rels/.rels"
	}
	i := strings.LastIndexByte(owner, '/')
	return owner[:i+1] + "_rels/" + owner[i+1:] + ".rels"
}

// resolve resolves a relationship target against its owner (ECMA-376 Part 2,
// 6.4), ignoring any fragment or query.
func resolve(owner, target string) (string, bool) {
	if i := strings.IndexAny(target, "#?"); i >= 0 {
		target = target[:i]
	}
	if target == "" {
		return owner, owner != ""
	}
	if i := strings.IndexByte(target, ':'); i >= 0 && !strings.Contains(target[:i], "/") {
		return "", false // an absolute URI names no part
	}
	var segments []string
	if !strings.HasPrefix(target, "/") {
		if owner != "" {
			segments = strings.Split(owner[1:], "/")
			segments = segments[:len(segments)-1]
		}
	} else {
		target = target[1:]
	}
	for s := range strings.SplitSeq(target, "/") {
		switch s {
		case ".":
		case "..":
			// One that would climb above the root is dropped (RFC 3986, 5.2.4).
			segments = segments[:max(len(segments)-1, 0)]
		default:
			segments = append(segments, s)
		}
	}
	name := normalize("/" + strings.Join(segments, "/"))
	return name, ValidName(name)
}

// relativeTarget is the reference to the part to as written in the
// relationships of owner.
func relativeTarget(owner, to string) string {
	if owner == "" {
		return to[1:]
	}
	dir := owner[:strings.LastIndexByte(owner, '/')+1]
	up := ""
	for !strings.HasPrefix(to, dir) {
		dir = dir[:strings.LastIndexByte(dir[:len(dir)-1], '/')+1]
		up += "../"
	}
	rel := up + to[len(dir):]
	if i := strings.IndexByte(rel, ':'); i >= 0 && !strings.Contains(rel[:i], "/") {
		rel = "./" + rel
	}
	return rel
}
