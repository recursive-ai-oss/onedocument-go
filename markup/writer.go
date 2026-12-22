package markup

import (
	"errors"
	"io"
	"strconv"

	"recursiveai.org/go/onedocument/internal/xmltok"
)

func appendEscapedAll(dst []byte, s string) []byte { return xmltok.AppendEscaped(dst, s, true) }

const flushAt = 32 << 10

// Writer writes XML front to back, for parts too large to build as a tree. It
// adds no indentation and writes names as given: the caller chooses the
// prefixes and declares them. Text and attribute values are escaped, and
// characters XML cannot carry become U+FFFD.
//
// The first error is kept and returned by Close.
type Writer struct {
	w     io.Writer
	buf   []byte
	names []byte // of the open elements
	marks []int
	inTag bool
	err   error
}

// NewWriter returns a Writer on w. Output is buffered until Close.
func NewWriter(w io.Writer) *Writer { return &Writer{w: w, buf: make([]byte, 0, flushAt+4096)} }

var errMisuse = errors.New("markup: call out of place")

func (w *Writer) flush(at int) {
	if len(w.buf) < at {
		return
	}
	if w.err == nil && len(w.buf) > 0 {
		_, w.err = w.w.Write(w.buf)
	}
	w.buf = w.buf[:0]
}

func (w *Writer) closeTag() {
	if w.inTag {
		w.buf = append(w.buf, '>')
		w.inTag = false
	}
}

// Declaration writes the XML declaration used by Office parts.
func (w *Writer) Declaration() {
	w.buf = append(w.buf, `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`+"\r\n"...)
}

// Start opens an element with a qualified name such as "x:row".
func (w *Writer) Start(name string) {
	w.closeTag()
	w.flush(flushAt)
	w.buf = append(append(w.buf, '<'), name...)
	w.marks = append(w.marks, len(w.names))
	w.names = append(w.names, name...)
	w.inTag = true
}

func (w *Writer) attr(name string) bool {
	if !w.inTag {
		if w.err == nil {
			w.err = errMisuse
		}
		return false
	}
	w.buf = append(append(append(w.buf, ' '), name...), '=', '"')
	return true
}

// Attr adds an attribute to the element just started.
func (w *Writer) Attr(name, value string) {
	if w.attr(name) {
		w.buf = append(xmltok.AppendEscaped(w.buf, value, true), '"')
	}
}

// AttrInt is Attr for an integer.
func (w *Writer) AttrInt(name string, value int64) {
	if w.attr(name) {
		w.buf = append(strconv.AppendInt(w.buf, value, 10), '"')
	}
}

// Text writes character data.
func (w *Writer) Text(s string) {
	w.closeTag()
	w.buf = xmltok.AppendEscaped(w.buf, s, false)
	w.flush(flushAt)
}

// Raw writes bytes that are already well-formed XML content.
func (w *Writer) Raw(b []byte) {
	w.closeTag()
	w.buf = append(w.buf, b...)
	w.flush(flushAt)
}

// End closes the innermost open element.
func (w *Writer) End() {
	if len(w.marks) == 0 {
		if w.err == nil {
			w.err = errMisuse
		}
		return
	}
	mark := w.marks[len(w.marks)-1]
	w.marks = w.marks[:len(w.marks)-1]
	if w.inTag {
		w.buf = append(w.buf, "/>"...)
		w.inTag = false
	} else {
		w.buf = append(append(append(w.buf, "</"...), w.names[mark:]...), '>')
	}
	w.names = w.names[:mark]
}

// Close ends the elements still open and writes what is buffered. It does not
// close the underlying writer.
func (w *Writer) Close() error {
	for len(w.marks) > 0 {
		w.End()
	}
	w.flush(0)
	return w.err
}
