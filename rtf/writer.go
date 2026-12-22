package rtf

import (
	"errors"
	"io"
	"strconv"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/internal/rtftext"
)

// Writer writes RTF. The output is 7-bit ASCII except for binary data: other
// characters are written as \uN words with "?" as their fallback, which needs
// \uc1, the default. A space that ends a control word is added where the next
// byte needs one.
//
// Errors of the underlying writer stick: later calls do nothing and
// [Writer.Close] returns the first.
type Writer struct {
	w     io.Writer
	buf   []byte
	depth int
	word  bool // the last thing written is a control word
	err   error
}

// NewWriter returns a Writer on w. The output is buffered until
// [Writer.Close].
func NewWriter(w io.Writer) *Writer { return &Writer{w: w} }

func (w *Writer) flush(limit int) {
	if len(w.buf) < limit {
		return
	}
	if w.err == nil {
		_, w.err = w.w.Write(w.buf)
	}
	w.buf = w.buf[:0]
}

// OpenGroup writes "{".
func (w *Writer) OpenGroup() {
	w.buf = append(w.buf, '{')
	w.depth++
	w.word = false
}

// OpenDestination opens a group with the ignorable destination name:
// "{\*\name".
func (w *Writer) OpenDestination(name string) {
	w.OpenGroup()
	w.Symbol('*')
	w.Word(name)
}

// CloseGroup writes "}". A call with no group open is an error.
func (w *Writer) CloseGroup() {
	if w.depth == 0 {
		if w.err == nil {
			w.err = errors.New("rtf: no group to close")
		}
		return
	}
	w.depth--
	w.buf = append(w.buf, '}')
	w.word = false
	w.flush(32 << 10)
}

// Word writes a control word without a number. name must be letters.
func (w *Writer) Word(name string) {
	w.buf = append(append(w.buf, '\\'), name...)
	w.word = true
}

// WordParam writes a control word with a number.
func (w *Writer) WordParam(name string, n int) {
	w.Word(name)
	w.buf = strconv.AppendInt(w.buf, int64(n), 10)
}

// Symbol writes the control symbol of one ASCII character.
func (w *Writer) Symbol(c byte) {
	w.buf = append(w.buf, '\\', c)
	w.word = false
}

// Hex writes a byte as \'hh.
func (w *Writer) Hex(b byte) {
	const digits = "0123456789abcdef"
	w.buf = append(w.buf, '\\', '\'', digits[b>>4], digits[b&15])
	w.word = false
}

func (w *Writer) plain(c byte) {
	if w.word && (isLetter(c) || isDigit(c) || c == ' ' || c == '-') {
		w.buf = append(w.buf, ' ')
	}
	w.word = false
	w.buf = append(w.buf, c)
}

// Text writes text, escaping it. A tab is written as \tab, a line feed as
// \line, the no-break space, soft hyphen and no-break hyphen as their control
// symbols, and other control characters as \'hh.
func (w *Writer) Text(s string) {
	for _, r := range s {
		switch {
		case r == '\\' || r == '{' || r == '}':
			w.Symbol(byte(r))
		case r == '\t':
			w.Word("tab")
		case r == '\n':
			w.Word("line")
		case r < ' ' || r == 0x7f:
			w.Hex(byte(r))
		case r < 0x80:
			w.plain(byte(r))
		case r == 0xa0:
			w.Symbol('~')
		case r == 0xad:
			w.Symbol('-')
		case r == 0x2011:
			w.Symbol('_')
		case r > 0xffff:
			hi, lo := utf16.EncodeRune(r)
			w.unicode(hi)
			w.unicode(lo)
		default:
			w.unicode(r)
		}
		w.flush(32 << 10)
	}
}

func (w *Writer) unicode(r rune) {
	w.WordParam("u", int(int16(r)))
	w.plain('?')
}

// Binary writes data as \binN followed by the bytes themselves.
func (w *Writer) Binary(data []byte) {
	w.WordParam("bin", len(data))
	w.buf = append(w.buf, ' ')
	w.buf = append(w.buf, data...)
	w.word = false
	w.flush(32 << 10)
}

// HexData writes data as hexadecimal digits, as picture and object data is
// usually written, with a line break after every 64 bytes.
func (w *Writer) HexData(data []byte) {
	const digits = "0123456789abcdef"
	for i, b := range data {
		if i > 0 && i%64 == 0 {
			w.buf = append(w.buf, '\r', '\n')
			w.word = false
			w.flush(32 << 10)
		}
		w.plain(digits[b>>4])
		w.plain(digits[b&15])
	}
}

// Newline writes a line break, which readers ignore.
func (w *Writer) Newline() {
	w.buf = append(w.buf, '\r', '\n')
	w.word = false
}

// Raw writes bytes that are already RTF, such as a group kept from a file.
func (w *Writer) Raw(b []byte) {
	w.buf = append(w.buf, b...)
	w.word = false
	w.flush(32 << 10)
}

// Close closes the groups still open and writes what is buffered. It does not
// close the underlying writer.
func (w *Writer) Close() error {
	for w.depth > 0 {
		w.CloseGroup()
	}
	w.flush(1)
	return w.err
}

// CharsetCodePage returns the Windows code page of a \fcharsetN value of a
// font table (RTF 1.9.1, "Font Table"). The default charset, the symbol
// charset and unknown values have none.
func CharsetCodePage(charset int) (int, bool) { return rtftext.CharsetCodePage(charset) }

// DecodeCodePage converts bytes of a code page to text. It reads the Windows
// code pages 874, 932, 936, 949, 950 and 1250 to 1258, the DOS code pages
// 437, 850, 852 and 866, the Macintosh Roman and Cyrillic pages (10000 and
// 10007) and UTF-8 (65001). A sequence a page does not have, and every byte
// above 127 of another page, reads as U+FFFD.
func DecodeCodePage(codePage int, b []byte) string { return rtftext.Decode(codePage, b) }
