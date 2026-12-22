package csv

import (
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Writer writes delimited text. Fields are added one at a time with
// [Writer.Text] and [Writer.Number] and closed by [Writer.EndRecord], or a
// whole record at once with [Writer.Write]. Output is buffered; call
// [Writer.Flush] at the end. Errors are kept and returned by Flush.
type Writer struct {
	cfg     config
	out     io.Writer
	buf     []byte
	enc     []byte
	fields  int
	started bool
	err     error
}

// NewWriter returns a Writer to w. By default it writes UTF-8 with a
// byte-order mark, commas, CR LF, quotes only where needed and formula text
// escaped. ASCII and ISO 8859-1 and Windows-1252 output has no mark, and
// writes "?" for a character it has no byte for.
func NewWriter(w io.Writer, opts ...Option) *Writer {
	c := newConfig(opts)
	if c.delimiter == 0 {
		c.delimiter = ','
	}
	return &Writer{cfg: c, out: w, err: c.check()}
}

// sep writes what goes before a field.
func (w *Writer) sep() {
	if w.fields > 0 {
		w.buf = utf8.AppendRune(w.buf, w.cfg.delimiter)
	}
	w.fields++
}

func (w *Writer) quote(s string) {
	w.buf = utf8.AppendRune(w.buf, w.cfg.quote)
	for _, r := range s {
		if r == w.cfg.quote {
			w.buf = utf8.AppendRune(w.buf, r)
		}
		w.buf = utf8.AppendRune(w.buf, r)
	}
	w.buf = utf8.AppendRune(w.buf, w.cfg.quote)
}

// Text adds a text field.
func (w *Writer) Text(s string) {
	first := !w.started && w.fields == 0
	w.sep()
	if s == "" {
		return
	}
	if !w.cfg.noEscape && strings.IndexByte("=+-@\t\r", s[0]) >= 0 {
		w.quote("'" + s)
		return
	}
	if w.cfg.quoteAll || strings.ContainsRune(s, w.cfg.delimiter) || strings.ContainsRune(s, w.cfg.quote) ||
		strings.ContainsAny(s, "\r\n") || first && strings.HasPrefix(s, "sep=") {
		w.quote(s)
		return
	}
	w.buf = append(w.buf, s...)
}

// Number adds a number, written as the shortest text that reads back as the
// same value. It is never escaped. A NaN or infinity gives an empty field.
func (w *Writer) Number(v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		w.sep()
		return
	}
	format := byte('f')
	if a := math.Abs(v); a != 0 && (a < 1e-7 || a >= 1e21) {
		format = 'E'
	}
	w.plain(string(strconv.AppendFloat(nil, v, format, -1, 64)))
}

// plain adds a field that is not to be escaped: a number, or a value written
// as a spreadsheet shows it.
func (w *Writer) plain(s string) {
	w.sep()
	if s != "" && (w.cfg.quoteAll || strings.ContainsRune(s, w.cfg.delimiter) ||
		strings.ContainsRune(s, w.cfg.quote) || strings.ContainsAny(s, "\r\n")) {
		w.quote(s)
		return
	}
	w.buf = append(w.buf, s...)
}

// EndRecord ends the record.
func (w *Writer) EndRecord() {
	w.buf = append(w.buf, w.cfg.lineEnding...)
	w.fields, w.started = 0, true
	if len(w.buf) >= chunk {
		w.flush()
	}
}

// Write writes a record of text fields.
func (w *Writer) Write(record []string) error {
	for _, s := range record {
		w.Text(s)
	}
	w.EndRecord()
	return w.err
}

// Flush writes what is buffered and returns the first error.
func (w *Writer) Flush() error {
	w.flush()
	return w.err
}

func (w *Writer) encode(r rune) {
	switch w.cfg.encoding {
	case UTF16LE, UTF16BE:
		put := func(u rune) {
			a, b := byte(u), byte(u>>8)
			if w.cfg.encoding == UTF16BE {
				a, b = b, a
			}
			w.enc = append(w.enc, a, b)
		}
		if a, b := utf16.EncodeRune(r); a != utf8.RuneError {
			put(a)
			put(b)
		} else {
			put(r)
		}
	case Windows1252:
		for i, m := range windows1252 {
			if m == r {
				w.enc = append(w.enc, byte(0x80+i))
				return
			}
		}
		if r >= 0x80 && r < 0xA0 || r > 0xFF {
			r = '?'
		}
		w.enc = append(w.enc, byte(r))
	default:
		if r > 0xFF || w.cfg.encoding == ASCII && r > 0x7F {
			r = '?'
		}
		w.enc = append(w.enc, byte(r))
	}
}

// head writes the byte-order mark once.
func (w *Writer) head() []byte {
	if w.cfg.noBOM {
		return nil
	}
	switch w.cfg.encoding {
	case AutoEncoding, UTF8:
		return []byte{0xEF, 0xBB, 0xBF}
	case UTF16LE:
		return []byte{0xFF, 0xFE}
	case UTF16BE:
		return []byte{0xFE, 0xFF}
	}
	return nil
}

func (w *Writer) flush() {
	if w.err != nil || len(w.buf) == 0 {
		return
	}
	// Records end at a character boundary, so the buffer can be converted whole.
	data := w.buf
	if w.cfg.encoding != AutoEncoding && w.cfg.encoding != UTF8 {
		w.enc = w.enc[:0]
		for _, r := range string(w.buf) {
			w.encode(r)
		}
		data = w.enc
	}
	if head := w.head(); head != nil {
		if _, w.err = w.out.Write(head); w.err != nil {
			return
		}
		w.cfg.noBOM = true
	}
	_, w.err = w.out.Write(data)
	w.buf = w.buf[:0]
}
