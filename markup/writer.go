package markup

import (
	"io"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/xmltok"
)

func appendEscapedAll(dst []byte, s string) []byte { return xmltok.AppendEscaped(dst, s, true) }

const flushAt = 32 << 10

// Writer writes XML front to back, for parts too large to build as a tree. It
// adds no indentation and writes names as given: the caller chooses the
// prefixes and declares them. Text and attribute values are escaped.
//
// A call out of place, a name that is not one, an attribute written twice under
// one name and a character XML cannot carry are errors. The first error is kept
// and returned by Close; what was written is then not to be used. Errors of a
// call match [diag.ErrInvalid].
type Writer struct {
	w     io.Writer
	buf   []byte
	names []byte // of the open elements
	marks []int
	attrs [][2]int // where the names of the open tag's attributes are in buf
	inTag bool
	err   error
}

// NewWriter returns a Writer on w. Output is buffered until Close.
func NewWriter(w io.Writer) *Writer { return &Writer{w: w, buf: make([]byte, 0, flushAt+4096)} }

func (w *Writer) fail(msg string) {
	if w.err == nil {
		w.err = diag.NewError(diag.ErrInvalid, "xml.invalid-write", diag.Location{}, msg)
	}
}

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

func (w *Writer) chars(s string) {
	if !xmltok.ValidString(s) {
		w.fail("a character XML cannot carry")
	}
}

// Declaration writes the XML declaration used by Office parts.
func (w *Writer) Declaration() {
	w.buf = append(w.buf, `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`+"\r\n"...)
}

// Start opens an element with a qualified name such as "x:row".
func (w *Writer) Start(name string) {
	if !xmltok.ValidName(name, true) {
		w.fail("not an element name: " + name)
	}
	w.closeTag()
	w.flush(flushAt)
	w.buf = append(append(w.buf, '<'), name...)
	w.marks = append(w.marks, len(w.names))
	w.names = append(w.names, name...)
	w.attrs = w.attrs[:0]
	w.inTag = true
}

func (w *Writer) attr(name string) bool {
	switch {
	case !w.inTag:
		w.fail("an attribute belongs right after the start of its element")
		return false
	case !xmltok.ValidName(name, true):
		w.fail("not an attribute name: " + name)
	}
	for _, a := range w.attrs {
		if string(w.buf[a[0]:a[1]]) == name {
			w.fail("an attribute is written twice: " + name)
		}
	}
	w.buf = append(w.buf, ' ')
	w.attrs = append(w.attrs, [2]int{len(w.buf), len(w.buf) + len(name)})
	w.buf = append(append(w.buf, name...), '=', '"')
	return true
}

// Attr adds an attribute to the element just started.
func (w *Writer) Attr(name, value string) {
	if w.attr(name) {
		w.chars(value)
		w.buf = append(xmltok.AppendEscaped(w.buf, value, true), '"')
	}
}

// AttrInt is Attr for an integer.
func (w *Writer) AttrInt(name string, value int64) {
	if w.attr(name) {
		w.buf = append(strconv.AppendInt(w.buf, value, 10), '"')
	}
}

// Namespace declares a namespace on the element just started; the prefix ""
// declares the default namespace.
func (w *Writer) Namespace(prefix, uri string) {
	name := "xmlns"
	if prefix != "" {
		if !xmltok.ValidName(prefix, false) || prefix == "xmlns" || uri == "" {
			w.fail("not a namespace declaration")
		}
		name += ":" + prefix
	}
	w.Attr(name, uri)
}

// Text writes character data.
func (w *Writer) Text(s string) {
	w.chars(s)
	w.closeTag()
	w.buf = xmltok.AppendEscaped(w.buf, s, false)
	w.flush(flushAt)
}

// CDATA writes s as a CDATA section, or as several where s holds "]]>".
func (w *Writer) CDATA(s string) {
	w.chars(s)
	w.closeTag()
	w.buf = append(w.buf, "<![CDATA["...)
	w.buf = append(w.buf, strings.ReplaceAll(s, "]]>", "]]]]><![CDATA[>")...)
	w.buf = append(w.buf, "]]>"...)
	w.flush(flushAt)
}

// Comment writes a comment, which may not hold "--" or end in "-".
func (w *Writer) Comment(s string) {
	w.chars(s)
	if strings.Contains(s, "--") || strings.HasSuffix(s, "-") {
		w.fail(`a comment may not hold "--" or end in "-"`)
	}
	w.closeTag()
	w.buf = append(append(append(w.buf, "<!--"...), s...), "-->"...)
	w.flush(flushAt)
}

// ProcInst writes a processing instruction. The target may not be "xml" in any
// case, and data may not hold "?>".
func (w *Writer) ProcInst(target, data string) {
	w.chars(data)
	if !xmltok.ValidName(target, false) || strings.EqualFold(target, "xml") || strings.Contains(data, "?>") {
		w.fail("not a processing instruction")
	}
	w.closeTag()
	w.buf = append(append(w.buf, "<?"...), target...)
	if data != "" {
		w.buf = append(append(w.buf, ' '), data...)
	}
	w.buf = append(w.buf, "?>"...)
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
		w.fail("there is no element to end")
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
