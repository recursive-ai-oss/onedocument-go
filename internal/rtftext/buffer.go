package rtftext

import "unicode/utf8"

// Buffer joins the pieces of one stretch of text. Bytes are held until
// something else follows, so that a double-byte character split between an
// escape and a literal byte still decodes. After a \u word the given number of
// fallback characters is skipped (RTF 1.9.1, "Unicode RTF").
type Buffer struct {
	bytes []byte
	cp    int
	high  rune // a high surrogate waiting for its other half
	skip  int
	out   []byte
}

// Bytes adds character data of a code page.
func (b *Buffer) Bytes(cp int, data []byte) {
	if b.skip > 0 {
		n := min(b.skip, len(data))
		b.skip -= n
		data = data[n:]
	}
	if len(data) == 0 {
		return
	}
	if cp != b.cp {
		b.decode()
		b.cp = cp
	}
	b.surrogate()
	b.bytes = append(b.bytes, data...)
}

// Skip counts a control word or symbol as one fallback character and reports
// whether it is one, and so to be ignored.
func (b *Buffer) Skip() bool {
	if b.skip > 0 {
		b.skip--
		return true
	}
	return false
}

// SkipWord is Skip for a control word. One that stands for a character (see
// Words) is skipped with all that is still to skip. The specification counts it
// as one character (RTF 1.9.1, "Unicode RTF"), but Word, given \uc2 and then
// \emdash and a question mark, shows the question mark: the dash was the whole
// fallback.
func (b *Buffer) SkipWord(name string) bool {
	if !b.Skip() {
		return false
	}
	if _, ok := Words[name]; ok {
		b.skip = 0
	}
	return true
}

// Boundary ends the skipping of fallback characters, as a brace does.
func (b *Buffer) Boundary() { b.skip = 0 }

// Unicode adds the code unit of a \u word, after which uc characters are
// skipped. A surrogate without its partner reads as U+FFFD.
func (b *Buffer) Unicode(param, uc int) {
	b.decode()
	r := rune(param) & 0xFFFF
	if param > 0xFFFF && param <= utf8.MaxRune {
		r = rune(param)
	}
	switch {
	case r >= 0xD800 && r < 0xDC00:
		b.surrogate()
		b.high = r
	case r >= 0xDC00 && r < 0xE000 && b.high != 0:
		b.out = utf8.AppendRune(b.out, 0x10000+(b.high-0xD800)<<10+r-0xDC00)
		b.high = 0
	default:
		b.surrogate()
		b.out = utf8.AppendRune(b.out, r)
	}
	b.skip = max(uc, 0)
}

// String adds text that is already decoded.
func (b *Buffer) String(s string) {
	b.decode()
	b.surrogate()
	b.out = append(b.out, s...)
}

func (b *Buffer) surrogate() {
	if b.high != 0 {
		b.out = utf8.AppendRune(b.out, utf8.RuneError)
		b.high = 0
	}
}

func (b *Buffer) decode() {
	if len(b.bytes) > 0 {
		b.out = append(b.out, Decode(b.cp, b.bytes)...)
		b.bytes = b.bytes[:0]
	}
}

// Len reports whether there is text to take: it is zero only when there is
// none.
func (b *Buffer) Len() int { return len(b.out) + len(b.bytes) }

// Take returns the text collected so far and empties the buffer. A pending
// high surrogate and the count of characters to skip stay.
func (b *Buffer) Take() string {
	b.decode()
	s := string(b.out)
	b.out = b.out[:0]
	return s
}

// Flush is Take at the end of the text, where a high surrogate that is still
// waiting reads as U+FFFD.
func (b *Buffer) Flush() string {
	b.decode()
	b.surrogate()
	return b.Take()
}
