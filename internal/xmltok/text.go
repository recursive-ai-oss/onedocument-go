package xmltok

import (
	"bytes"
	"io"
	"unicode/utf16"
	"unicode/utf8"
)

// NeedsText reports whether the raw bytes of character data differ from their
// value.
func NeedsText(raw []byte) bool {
	return bytes.IndexByte(raw, '&') >= 0 || bytes.IndexByte(raw, '\r') >= 0
}

// NeedsAttr reports whether the raw bytes of an attribute value differ from the
// value.
func NeedsAttr(raw []byte) bool {
	for _, c := range raw {
		if c == '&' || c == '\r' || c == '\n' || c == '\t' {
			return true
		}
	}
	return false
}

// AppendText appends the value of character data: references are decoded and
// line ends normalised (XML 1.0, 2.11). raw must have been accepted by a
// Decoder.
func AppendText(dst, raw []byte) []byte { return unescape(dst, raw, false) }

// AppendAttr appends the value of an attribute, additionally turning literal
// white space into spaces (XML 1.0, 3.3.3).
func AppendAttr(dst, raw []byte) []byte { return unescape(dst, raw, true) }

// AppendLines appends raw with line ends normalised and nothing decoded, which
// is the value of a CDATA section.
func AppendLines(dst, raw []byte) []byte {
	for {
		i := bytes.IndexByte(raw, '\r')
		if i < 0 {
			return append(dst, raw...)
		}
		dst = append(append(dst, raw[:i]...), '\n')
		if i+1 < len(raw) && raw[i+1] == '\n' {
			i++
		}
		raw = raw[i+1:]
	}
}

func unescape(dst, raw []byte, attr bool) []byte {
	for i := 0; i < len(raw); {
		switch c := raw[i]; c {
		case '&':
			r, n := decodeReference(raw[i:])
			if n == 0 {
				dst = append(dst, c)
				i++
				continue
			}
			dst = utf8.AppendRune(dst, r)
			i += n
		case '\r':
			if i+1 < len(raw) && raw[i+1] == '\n' {
				i++
			}
			c = '\n'
			fallthrough
		case '\n', '\t':
			if attr {
				c = ' '
			}
			dst = append(dst, c)
			i++
		default:
			dst = append(dst, c)
			i++
		}
	}
	return dst
}

// ValidString reports whether s is UTF-8 holding only characters XML can carry.
func ValidString(s string) bool {
	for i := 0; i < len(s); {
		if c := s[i]; c < 0x80 {
			if c < 0x20 && c != '\t' && c != '\n' && c != '\r' {
				return false
			}
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n == 1 || !isChar(r) {
			return false
		}
		i += n
	}
	return true
}

// AppendEscaped appends s escaped as character data, or as the content of a
// double-quoted attribute value when attr is set. Characters XML cannot carry
// are replaced by U+FFFD.
func AppendEscaped(dst []byte, s string, attr bool) []byte {
	last := 0
	for i := 0; i < len(s); {
		var esc string
		n := 1
		switch c := s[i]; {
		case c == '&':
			esc = "&amp;"
		case c == '<':
			esc = "&lt;"
		case c == '>':
			esc = "&gt;"
		case c == '\r':
			esc = "&#13;"
		case c == '"' && attr:
			esc = "&quot;"
		case c == '\n' && attr:
			esc = "&#10;"
		case c == '\t' && attr:
			esc = "&#9;"
		case c == '\n' || c == '\t':
		case c < 0x20:
			esc = "\uFFFD"
		case c >= 0x80:
			var r rune
			r, n = utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && n == 1 || !isChar(r) {
				esc = "\uFFFD"
			}
		}
		if esc != "" {
			dst = append(append(dst, s[last:i]...), esc...)
			last = i + n
		}
		i += n
	}
	return append(dst, s[last:]...)
}

// Encoding is the encoding of an XML document.
type Encoding uint8

// The encodings told apart by their first bytes (XML 1.0, appendix F).
const (
	UTF8 Encoding = iota
	UTF16LE
	UTF16BE
	UTF32
)

// Detect returns the encoding of a document that starts with b and the length
// of its byte order mark.
func Detect(b []byte) (Encoding, int) {
	var h [4]byte
	n := copy(h[:], b)
	switch {
	case n == 4 && (h == [4]byte{0xFF, 0xFE, 0, 0} || h == [4]byte{0, 0, 0xFE, 0xFF}):
		return UTF32, 4
	case n == 4 && (h == [4]byte{'<', 0, 0, 0} || h == [4]byte{0, 0, 0, '<'}):
		return UTF32, 0
	case n >= 2 && h[0] == 0xFF && h[1] == 0xFE:
		return UTF16LE, 2
	case n >= 2 && h[0] == 0xFE && h[1] == 0xFF:
		return UTF16BE, 2
	case n >= 2 && h[0] == '<' && h[1] == 0:
		return UTF16LE, 0
	case n >= 2 && h[0] == 0 && h[1] == '<':
		return UTF16BE, 0
	case n >= 3 && h[0] == 0xEF && h[1] == 0xBB && h[2] == 0xBF:
		return UTF8, 3
	}
	return UTF8, 0
}

func unit(b []byte, e Encoding) rune {
	if e == UTF16BE {
		return rune(b[0])<<8 | rune(b[1])
	}
	return rune(b[1])<<8 | rune(b[0])
}

// appendUTF8 transcodes as much of src as is complete. It returns the number of
// bytes used and whether they were all valid.
func appendUTF8(dst, src []byte, e Encoding) ([]byte, int, bool) {
	i := 0
	for i+1 < len(src) {
		r := unit(src[i:], e)
		n := 2
		if utf16.IsSurrogate(r) {
			if r >= 0xDC00 {
				return dst, i, false
			}
			if i+3 >= len(src) {
				break
			}
			if r = utf16.DecodeRune(r, unit(src[i+2:], e)); r == utf8.RuneError {
				return dst, i, false
			}
			n = 4
		}
		dst = utf8.AppendRune(dst, r)
		i += n
	}
	return dst, i, true
}

// DecodeUTF16 converts UTF-16 without its byte order mark to UTF-8. On invalid
// input it returns the offset of the first bad byte and false.
func DecodeUTF16(src []byte, e Encoding) ([]byte, int, bool) {
	dst, n, ok := appendUTF8(make([]byte, 0, len(src)/2+len(src)/8), src, e)
	return dst, n, ok && n == len(src)
}

// EncodeUTF16 converts valid UTF-8 to UTF-16, appending to dst.
func EncodeUTF16(dst, src []byte, e Encoding) []byte {
	put := func(u rune) {
		if e == UTF16BE {
			dst = append(dst, byte(u>>8), byte(u))
		} else {
			dst = append(dst, byte(u), byte(u>>8))
		}
	}
	for len(src) > 0 {
		r, n := utf8.DecodeRune(src)
		src = src[n:]
		if r >= 0x10000 {
			hi, lo := utf16.EncodeRune(r)
			put(hi)
			put(lo)
		} else {
			put(r)
		}
	}
	return dst
}

// OffsetUTF16 returns the offset in UTF-16 of the character at offset n of its
// UTF-8 conversion.
func OffsetUTF16(utf8Data []byte, n int) int {
	units := 0
	for _, r := range string(utf8Data[:min(n, len(utf8Data))]) {
		units += max(utf16.RuneLen(r), 1)
	}
	return 2 * units
}

type transcoder struct {
	r       io.Reader
	e       Encoding
	in, out []byte
	pos     int
	err     error
	bad     error
}

// NewUTF16Reader returns a reader of the UTF-8 form of r, which holds UTF-16
// without a byte order mark. Invalid UTF-16 is reported as bad.
func NewUTF16Reader(r io.Reader, e Encoding, bad error) io.Reader {
	return &transcoder{r: r, e: e, in: make([]byte, 0, 32<<10), bad: bad}
}

func (t *transcoder) Read(p []byte) (int, error) {
	for t.pos >= len(t.out) {
		if t.err != nil {
			return 0, t.err
		}
		n, err := t.r.Read(t.in[len(t.in):cap(t.in)])
		t.in = t.in[:len(t.in)+n]
		out, used, ok := appendUTF8(t.out[:0], t.in, t.e)
		t.out, t.pos = out, 0
		t.in = t.in[:copy(t.in, t.in[used:])]
		switch {
		case !ok, err == io.EOF && len(t.in) > 0:
			t.err = t.bad
		case err != nil:
			t.err = err
		}
	}
	n := copy(p, t.out[t.pos:])
	t.pos += n
	return n, nil
}
