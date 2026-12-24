package biff

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	nsMain    = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	nsRel     = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	xmlHeader = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\r\n"
)

// xmlWriter builds a part. Attributes are given as name and value pairs; a
// pair with an empty value is left out.
type xmlWriter struct{ b []byte }

func newXML(root string, attrs ...string) *xmlWriter {
	w := &xmlWriter{b: []byte(xmlHeader)}
	w.open(root, append([]string{"xmlns", nsMain, "xmlns:r", nsRel}, attrs...)...)
	return w
}

func (w *xmlWriter) tag(name string, attrs []string) {
	w.b = append(append(w.b, '<'), name...)
	for i := 0; i+1 < len(attrs); i += 2 {
		if attrs[i+1] == "" {
			continue
		}
		w.b = append(append(append(w.b, ' '), attrs[i]...), '=', '"')
		w.b = appendEscaped(w.b, attrs[i+1], true)
		w.b = append(w.b, '"')
	}
}

func (w *xmlWriter) open(name string, attrs ...string) {
	w.tag(name, attrs)
	w.b = append(w.b, '>')
}

func (w *xmlWriter) empty(name string, attrs ...string) {
	w.tag(name, attrs)
	w.b = append(w.b, '/', '>')
}

func (w *xmlWriter) close(name string) { w.b = append(append(append(w.b, '<', '/'), name...), '>') }

func (w *xmlWriter) text(s string) { w.b = appendEscaped(w.b, s, false) }

// elem writes an element that holds only text.
func (w *xmlWriter) elem(name, content string, attrs ...string) {
	w.tag(name, attrs)
	if keepsSpace(content) {
		w.b = append(w.b, ` xml:space="preserve"`...)
	}
	w.b = append(w.b, '>')
	w.text(content)
	w.close(name)
}

// keepsSpace reports that an element holding content says to keep its spaces.
func keepsSpace(content string) bool {
	return len(content) > 0 && (content[0] == ' ' || content[len(content)-1] == ' ' || strings.ContainsAny(content, "\n\t"))
}

// appendEscaped appends text as XML, writing characters XML cannot hold as
// _xHHHH_ (ECMA-376 Part 1, 22.9.2.19).
func appendEscaped(b []byte, s string, attr bool) []byte {
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '&':
			b = append(b, "&amp;"...)
		case c == '<':
			b = append(b, "&lt;"...)
		case c == '>':
			b = append(b, "&gt;"...)
		case c == '"' && attr:
			b = append(b, "&quot;"...)
		case c == '\n' && attr:
			b = append(b, "&#10;"...)
		case c == '\t' && attr:
			b = append(b, "&#9;"...)
		case c == '\r':
			b = append(b, "_x000D_"...)
		case c < 0x20 && c != '\n' && c != '\t':
			b = appendCharCode(b, rune(c))
		case c == '_' && isCharCode(s[i:]):
			b = append(b, "_x005F_"...)
		case c < utf8.RuneSelf:
			b = append(b, c)
		default:
			r, n := utf8.DecodeRuneInString(s[i:])
			if r == 0xFFFE || r == 0xFFFF {
				b = appendCharCode(b, r)
			} else {
				b = utf8.AppendRune(b, r)
			}
			i += n
			continue
		}
		i++
	}
	return b
}

// asRead is what an XML reader gives for text written by appendEscaped.
func asRead(s string) string {
	plain := true
	for i := 0; i < len(s) && plain; i++ {
		c := s[i]
		plain = c >= 0x20 && c < utf8.RuneSelf && c != '_' || c == '\n' || c == '\t'
	}
	if plain {
		return s
	}
	var b []byte
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '\r':
			b = append(b, "_x000D_"...)
		case r < 0x20 && r != '\n' && r != '\t', r == 0xFFFE, r == 0xFFFF:
			b = appendCharCode(b, r)
		case r == '_' && isCharCode(s[i:]):
			b = append(b, "_x005F_"...)
		default:
			b = utf8.AppendRune(b, r)
		}
		i += n
	}
	return string(b)
}

func appendCharCode(b []byte, r rune) []byte {
	const hex = "0123456789ABCDEF"
	return append(b, '_', 'x', hex[r>>12&15], hex[r>>8&15], hex[r>>4&15], hex[r&15], '_')
}

func isCharCode(s string) bool {
	if len(s) < 7 || s[1] != 'x' || s[6] != '_' {
		return false
	}
	_, err := strconv.ParseUint(s[2:6], 16, 16)
	return err == nil
}

func itoa(n int) string { return strconv.Itoa(n) }

// num is the shortest form of a number, "0" for one XML cannot hold.
func num(f float64) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "0"
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// flag is "1" when on, else left out.
func flag(on bool) string {
	if on {
		return "1"
	}
	return ""
}

func bit(on bool) string {
	if on {
		return "1"
	}
	return "0"
}

// opt is the number, or left out when it is the default.
func opt(n, def int) string {
	if n == def {
		return ""
	}
	return itoa(n)
}

func hexByte(b []byte) string {
	const hex = "0123456789ABCDEF"
	out := make([]byte, 0, 2*len(b))
	for _, c := range b {
		out = append(out, hex[c>>4], hex[c&15])
	}
	return string(out)
}
