package calc

import "unicode"

// Wildcard patterns as SEARCH, MATCH and the other lookups read them: '*'
// stands for any text, '?' for one character and '~' makes the next character
// literal. Case is ignored.

const anyRune rune = -1

// wildcard is a compiled pattern: the runs between the stars.
type wildcard struct {
	parts               [][]rune
	leadStar, trailStar bool
}

func foldRune(r rune) rune { return unicode.ToLower(unicode.ToUpper(r)) }

func foldRunes(s string) []rune {
	r := []rune(s)
	for i, x := range r {
		r[i] = foldRune(x)
	}
	return r
}

func compileWildcard(pattern string) wildcard {
	var w wildcard
	var part []rune
	p := []rune(pattern)
	for i := 0; i < len(p); i++ {
		switch r := p[i]; {
		case r == '*':
			if i == 0 {
				w.leadStar = true
			}
			w.trailStar = true
			if len(part) > 0 {
				w.parts = append(w.parts, part)
				part = nil
			}
			continue
		case r == '?':
			part = append(part, anyRune)
		case r == '~' && i+1 < len(p):
			i++
			part = append(part, foldRune(p[i]))
		default:
			part = append(part, foldRune(r))
		}
		w.trailStar = false
	}
	if len(part) > 0 {
		w.parts = append(w.parts, part)
	}
	return w
}

// matchesAt reports whether part stands at text[at:].
func matchesAt(c *Call, text []rune, at int, part []rune) bool {
	if at < 0 || at > len(text)-len(part) {
		return false
	}
	i := 0
	for i < len(part) && (part[i] == anyRune || part[i] == text[at+i]) {
		i++
	}
	c.Step(1 + i/16)
	return i == len(part)
}

// index returns the first place at or after from where part stands, or -1.
func index16(c *Call, text []rune, from int, part []rune) int {
	for at := from; at <= len(text)-len(part); at++ {
		if matchesAt(c, text, at, part) {
			return at
		}
	}
	return -1
}

// search returns where the first match of the pattern begins in the folded
// text, or -1. The match need not reach the end.
func (w wildcard) search(c *Call, text []rune) int {
	start, at := 0, 0
	for i, part := range w.parts {
		found := index16(c, text, at, part)
		if found < 0 {
			return -1
		}
		if i == 0 && !w.leadStar {
			start = found
		}
		at = found + len(part)
	}
	return start
}

// match reports whether the pattern covers the whole of s.
func (w wildcard) match(c *Call, s string) bool {
	text := foldRunes(s)
	parts := w.parts
	if len(parts) == 0 {
		return w.leadStar || w.trailStar || len(text) == 0
	}
	at := 0
	if !w.leadStar {
		if !matchesAt(c, text, 0, parts[0]) {
			return false
		}
		at = len(parts[0])
		parts = parts[1:]
		if len(parts) == 0 {
			return w.trailStar || at == len(text)
		}
	}
	end := len(text)
	if !w.trailStar {
		last := parts[len(parts)-1]
		end -= len(last)
		if end < at || !matchesAt(c, text, end, last) {
			return false
		}
		parts = parts[:len(parts)-1]
	}
	for _, part := range parts {
		found := index16(c, text[:end], at, part)
		if found < 0 {
			return false
		}
		at = found + len(part)
	}
	return true
}

// matchWildcard reports whether s matches the pattern as a whole.
func matchWildcard(c *Call, pattern, s string) bool {
	return compileWildcard(pattern).match(c, s)
}
