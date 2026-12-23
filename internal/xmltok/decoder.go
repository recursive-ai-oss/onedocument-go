// Package xmltok is a strict tokenizer for UTF-8 XML, following XML 1.0 (Fifth
// Edition) and Namespaces in XML 1.0, over a byte slice. It reports exact byte
// offsets, refuses document type declarations, and keeps its open elements in a
// slice rather than on the call stack.
//
// Tokens tile the input: apart from a byte order mark, every byte belongs to
// exactly one token.
package xmltok

import (
	"bytes"
	"errors"
	"io"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
)

// Kind is the kind of a token.
type Kind uint8

// The token kinds.
const (
	Text Kind = iota + 1
	CDATA
	Comment
	PI
	XMLDecl
	StartTag
	EndTag
)

// Token is one token, as offsets into the decoder's buffer.
type Token struct {
	Kind       Kind
	Start, End int
	// NameStart and NameEnd delimit the qualified name of a tag or the target
	// of a processing instruction.
	NameStart, NameEnd int
	// Prefix is the length of the name's prefix, 0 when it has none.
	Prefix      int
	SelfClosing bool
}

// Attr is one attribute of the last start tag, as offsets into the buffer.
type Attr struct {
	Name, NameEnd   int
	Value, ValueEnd int // between the quotes
	Prefix          int
}

// Binding is a namespace declaration in scope.
type Binding struct {
	Prefix, URI string
	// Canon is URI as mapped by the decoder's Canon function.
	Canon string
	prev  int
}

type frame struct {
	name, nameLen int // in names
	binds         int // number of bindings before this element
	prefix        int // length of the name's prefix
}

// ErrShort reports that the buffer ends inside a token and more input may
// follow. The decoder's state is unchanged.
var ErrShort = errors.New("xmltok: incomplete token")

// The namespaces reserved by Namespaces in XML 1.0, section 3.
const (
	XMLSpace   = "http://www.w3.org/XML/1998/namespace"
	XMLNSSpace = "http://www.w3.org/2000/xmlns/"
)

// Decoder reads tokens. Set the exported fields, then call Reset.
type Decoder struct {
	Part                        string // for error locations
	MaxDepth, MaxAttrs, MaxName int
	Canon                       func(string) string
	// Fragment allows element content: text and several elements at the top
	// level, and no XML declaration.
	Fragment bool

	buf   []byte
	pos   int
	base  int64 // input offset of buf[0]
	final bool

	stack []frame
	names []byte
	binds []Binding
	index map[string]int // prefix to its innermost binding, or -1
	strs  map[string]string
	attrs []Attr
	tmp   []byte

	// The prefix looked up last and its binding, or -1: most names of a part
	// have the same one. Every change of the bindings forgets it.
	last     string
	lastBind int
	lastOK   bool

	started, rootSeen bool
	popPending        bool // the bindings of a finished element are still visible
	popTo             int
}

// Reset starts decoding buf, which holds the whole input if final is true.
func (d *Decoder) Reset(buf []byte, final bool) {
	lim := diag.Limits{MaxXMLDepth: d.MaxDepth, MaxXMLAttributes: d.MaxAttrs, MaxXMLNameLength: d.MaxName}.WithDefaults()
	d.MaxDepth, d.MaxAttrs, d.MaxName = lim.MaxXMLDepth, lim.MaxXMLAttributes, lim.MaxXMLNameLength
	d.buf, d.pos, d.base, d.final = buf, 0, 0, final
	d.stack, d.names, d.binds, d.attrs = d.stack[:0], d.names[:0], d.binds[:0], d.attrs[:0]
	if d.index == nil {
		d.index, d.strs = map[string]int{}, map[string]string{}
	}
	clear(d.index)
	d.started, d.rootSeen, d.popPending = false, false, false
	d.Declare("xml", XMLSpace)
}

// Declare adds a namespace binding to the current scope; it seeds the context
// of a fragment.
func (d *Decoder) Declare(prefix, uri string) {
	prev, ok := d.index[prefix]
	if !ok {
		prev = -1
	}
	canon := uri
	if d.Canon != nil {
		canon = d.Canon(uri)
	}
	d.index[prefix] = len(d.binds)
	d.lastOK = false
	d.binds = append(d.binds, Binding{Prefix: prefix, URI: uri, Canon: canon, prev: prev})
}

// Buffer replaces the buffer while streaming: buf starts with the bytes that
// Pos had not yet consumed.
func (d *Decoder) Buffer(buf []byte, final bool) {
	d.base += int64(d.pos)
	d.buf, d.pos, d.final = buf, 0, final
}

// Bytes returns the current buffer.
func (d *Decoder) Bytes() []byte { return d.buf }

// Pos returns the offset in the buffer of the next token.
func (d *Decoder) Pos() int { return d.pos }

// Offset converts a buffer offset into an input offset.
func (d *Decoder) Offset(pos int) int64 { return d.base + int64(pos) }

// Depth returns the number of open elements.
func (d *Decoder) Depth() int { return len(d.stack) }

// Attrs returns the attributes of the start tag just returned, valid until the
// next call of Next.
func (d *Decoder) Attrs() []Attr { return d.attrs }

// Declared returns the declarations made by the element just opened by a start
// tag, valid until the next call of Next.
func (d *Decoder) Declared() []Binding {
	if d.popPending {
		return d.binds[d.popTo:]
	}
	if len(d.stack) == 0 {
		return nil
	}
	return d.binds[d.stack[len(d.stack)-1].binds:]
}

// InScope returns every declaration made so far that has not gone out of
// scope, outermost first.
func (d *Decoder) InScope() []Binding { return d.binds }

// Lookup returns the innermost binding of a prefix ("" for the default
// namespace). After an end tag or empty-element tag the element's own
// declarations stay in scope until the next call of Next.
func (d *Decoder) Lookup(prefix []byte) (Binding, bool) {
	i := d.binding(prefix)
	if i < 0 {
		return Binding{}, false
	}
	return d.binds[i], true
}

// binding returns the index of the innermost binding of prefix, or -1.
func (d *Decoder) binding(prefix []byte) int {
	if d.lastOK && string(prefix) == d.last {
		return d.lastBind
	}
	i, ok := d.index[string(prefix)]
	if !ok || i < 0 {
		return -1
	}
	d.last, d.lastBind, d.lastOK = d.binds[i].Prefix, i, true
	return i
}

func (d *Decoder) pop(to int) {
	for i := len(d.binds) - 1; i >= to; i-- {
		d.index[d.binds[i].Prefix] = d.binds[i].prev
	}
	if to < len(d.binds) {
		d.lastOK = false
	}
	d.binds = d.binds[:to]
}

func (d *Decoder) fail(code string, pos int, msg string) error {
	return diag.NewError(diag.ErrFormat, code, diag.At(d.Part, d.base+int64(pos)), msg)
}

func (d *Decoder) limit(name string, max, pos int) error {
	return &diag.LimitError{Limit: name, Max: int64(max), Location: diag.At(d.Part, d.base+int64(pos))}
}

// short is the answer when the buffer ends inside a token.
func (d *Decoder) short() error {
	if !d.final {
		return ErrShort
	}
	return d.fail("xml.unexpected-end", len(d.buf), "the input ends inside markup")
}

var bom = []byte{0xEF, 0xBB, 0xBF}

// Next returns the next token, or io.EOF after the last one.
func (d *Decoder) Next() (Token, error) {
	if d.popPending {
		d.pop(d.popTo)
		d.popPending = false
	}
	if !d.started {
		if len(d.buf) < 6 && !d.final {
			return Token{}, ErrShort
		}
		if !d.Fragment && bytes.HasPrefix(d.buf, bom) {
			d.pos = len(bom)
		}
	}
	if d.pos >= len(d.buf) {
		if !d.final {
			return Token{}, ErrShort
		}
		switch {
		case len(d.stack) > 0:
			return Token{}, d.fail("xml.unexpected-end", len(d.buf), "elements are still open at the end")
		case !d.rootSeen && !d.Fragment:
			return Token{}, d.fail("xml.no-root", len(d.buf), "there is no root element")
		}
		return Token{}, io.EOF
	}
	var t Token
	var err error
	b := d.buf[d.pos:]
	if b[0] != '<' {
		t, err = d.text()
	} else if len(b) < 2 {
		err = d.short()
	} else {
		switch b[1] {
		case '/':
			t, err = d.endTag()
		case '?':
			t, err = d.pi()
		case '!':
			t, err = d.bang()
		default:
			t, err = d.startTag()
		}
	}
	if err != nil {
		return Token{}, err
	}
	d.started = true
	d.pos = t.End
	return t, nil
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// IsSpace reports whether b is entirely XML white space.
func IsSpace(b []byte) bool {
	for _, c := range b {
		if !isSpace(c) {
			return false
		}
	}
	return true
}

// Classes of bytes in character data.
const (
	cPlain = iota
	cLt
	cAmp
	cBracket
	cBad
	cHigh
	cQuote
)

var textClass, anyClass [256]uint8

// nameByte marks the ASCII bytes of names: 1 may start one, 2 may continue one.
var nameByte [128]uint8

// nameASCII marks the ASCII characters of a name part: a name without the colon.
var nameASCII [256]bool

func init() {
	for c := 0; c < 256; c++ {
		switch {
		case c >= 0x80:
			anyClass[c] = cHigh
		case c < 0x20 && c != '\t' && c != '\n' && c != '\r':
			anyClass[c] = cBad
		}
	}
	textClass = anyClass
	textClass['<'], textClass['&'], textClass[']'] = cLt, cAmp, cBracket
	for c := 'a'; c <= 'z'; c++ {
		nameByte[c], nameByte[c-32] = 1, 1
	}
	nameByte['_'], nameByte[':'] = 1, 1
	for c := '0'; c <= '9'; c++ {
		nameByte[c] = 2
	}
	nameByte['-'], nameByte['.'] = 2, 2
	for c, class := range nameByte {
		nameASCII[c] = class != 0 && c != ':'
	}
}

// isChar is the Char production of XML 1.0 for non-ASCII runes.
func isChar(r rune) bool { return r != 0xFFFE && r != 0xFFFF }

// high validates the multi-byte character at i and returns its length.
func (d *Decoder) high(i int) (int, error) {
	r, n := utf8.DecodeRune(d.buf[i:])
	if r == utf8.RuneError && n == 1 {
		if !d.final && !utf8.FullRune(d.buf[i:]) {
			return 0, ErrShort
		}
		return 0, d.fail("xml.invalid-encoding", i, "the bytes are not valid UTF-8")
	}
	if !isChar(r) {
		return 0, d.fail("xml.invalid-character", i, "a character XML does not allow")
	}
	return n, nil
}

// chars validates that buf[from:to] holds only XML characters.
func (d *Decoder) chars(from, to int) error {
	for i := from; i < to; {
		switch anyClass[d.buf[i]] {
		case cPlain:
			i++
		case cBad:
			return d.fail("xml.invalid-character", i, "a character XML does not allow")
		default:
			n, err := d.high(i)
			if err != nil {
				return err
			}
			i += n
		}
	}
	return nil
}

// plain8 reports whether the eight bytes of b need no second look in text.
func plain8(b []byte) bool {
	_ = b[7]
	return textClass[b[0]]|textClass[b[1]]|textClass[b[2]]|textClass[b[3]]|
		textClass[b[4]]|textClass[b[5]]|textClass[b[6]]|textClass[b[7]] == cPlain
}

func (d *Decoder) text() (Token, error) {
	b, i := d.buf, d.pos
	end := bytes.IndexByte(b[i:], '<')
	if end < 0 {
		if !d.final {
			return Token{}, ErrShort
		}
		end = len(b)
	} else {
		end += i
	}
	if len(d.stack) == 0 && !d.Fragment {
		for ; i < end; i++ {
			if !isSpace(b[i]) {
				return Token{}, d.fail("xml.misplaced-content", i, "text outside the root element")
			}
		}
	}
	for i < end {
		if i+8 <= end && plain8(b[i:i+8]) {
			i += 8
			continue
		}
		switch textClass[b[i]] {
		case cPlain:
			i++
		case cAmp:
			n, err := d.reference(i, end)
			if err != nil {
				return Token{}, err
			}
			i += n
		case cBracket:
			if i+2 < end && b[i+1] == ']' && b[i+2] == '>' {
				return Token{}, d.fail("xml.invalid-character", i, `"]]>" in text`)
			}
			i++
		case cBad:
			return Token{}, d.fail("xml.invalid-character", i, "a character XML does not allow")
		default:
			n, err := d.high(i)
			if err != nil {
				return Token{}, err
			}
			i += n
		}
	}
	return Token{Kind: Text, Start: d.pos, End: end}, nil
}

// reference validates the entity or character reference at i, which must end
// before end, and returns its length.
func (d *Decoder) reference(i, end int) (int, error) {
	_, n := decodeReference(d.buf[i:end])
	if n == 0 {
		return 0, d.fail("xml.invalid-reference", i, "an unterminated or unknown reference")
	}
	return n, nil
}

// decodeReference decodes the reference at the start of b; the length is 0 if
// there is no valid one. Only the five predefined entities exist without a DTD.
func decodeReference(b []byte) (rune, int) {
	semi := bytes.IndexByte(b[:min(len(b), 32)], ';')
	if semi < 0 {
		return decodeLongReference(b)
	}
	name := b[1:semi]
	switch string(name) {
	case "amp":
		return '&', semi + 1
	case "lt":
		return '<', semi + 1
	case "gt":
		return '>', semi + 1
	case "quot":
		return '"', semi + 1
	case "apos":
		return '\'', semi + 1
	}
	if len(name) < 2 || name[0] != '#' {
		return 0, 0
	}
	digits, base := name[1:], rune(10)
	if digits[0] == 'x' {
		digits, base = digits[1:], 16
	}
	if len(digits) == 0 {
		return 0, 0
	}
	var r rune
	for _, c := range digits {
		var v rune
		switch {
		case c >= '0' && c <= '9':
			v = rune(c - '0')
		case base == 16 && c >= 'a' && c <= 'f':
			v = rune(c-'a') + 10
		case base == 16 && c >= 'A' && c <= 'F':
			v = rune(c-'A') + 10
		default:
			return 0, 0
		}
		if r = r*base + v; r > utf8.MaxRune {
			return 0, 0
		}
	}
	if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r >= 0xD800 && r <= 0xDFFF || !isChar(r) {
		return 0, 0
	}
	return r, semi + 1
}

// decodeLongReference handles a character reference padded with leading zeros.
func decodeLongReference(b []byte) (rune, int) {
	i := 2
	if len(b) > 2 && b[1] == '#' && b[2] == 'x' {
		i = 3
	} else if len(b) < 2 || b[1] != '#' {
		return 0, 0
	}
	z := i
	for z < len(b) && b[z] == '0' {
		z++
	}
	if z == i {
		return 0, 0
	}
	short := append(append([]byte{}, b[:i]...), b[z:min(len(b), z+16)]...)
	if i == len(short) || short[i] == ';' {
		return 0, 0
	}
	r, n := decodeReference(short)
	if n == 0 {
		return 0, 0
	}
	return r, n + z - i
}

// name scans a Name starting at i and returns its end and prefix length.
// Unless ncName is set it must be a qualified name.
func (d *Decoder) name(i int, ncName bool) (end, prefix int, err error) {
	if end, prefix, ok := d.asciiName(i, ncName); ok {
		return end, prefix, nil
	}
	b, start := d.buf, i
	colons := 0
	first := true // at the start of the name or of its local part
	for {
		if i >= len(b) {
			return 0, 0, d.short()
		}
		c := b[i]
		if c < 0x80 {
			class := nameByte[c]
			if class == 0 {
				break
			}
			if c == ':' {
				if ncName || colons > 0 || first {
					return 0, 0, d.fail("xml.invalid-name", start, "a name with a misplaced colon")
				}
				colons, prefix, first = 1, i-start, true
				i++
				continue
			}
			if first && class != 1 {
				return 0, 0, d.fail("xml.invalid-name", start, "a name starts with a character it may not")
			}
			i++
		} else {
			n, err := d.high(i)
			if err != nil {
				return 0, 0, err
			}
			r, _ := utf8.DecodeRune(b[i:])
			if !isNameStart(r) && (first || !isNameOnly(r)) {
				return 0, 0, d.fail("xml.invalid-name", start, "a name holds a character it may not")
			}
			i += n
		}
		first = false
		if i-start > d.MaxName {
			return 0, 0, d.limit("MaxXMLNameLength", d.MaxName, start)
		}
	}
	if first {
		return 0, 0, d.fail("xml.invalid-name", start, "a name is missing or incomplete")
	}
	return i, prefix, nil
}

// asciiName is name for the usual case, a well-formed name in ASCII with more
// input after it. Anything else it leaves to name, errors included.
func (d *Decoder) asciiName(i int, ncName bool) (end, prefix int, ok bool) {
	b := d.buf
	part := func(j int) (int, bool) {
		if j >= len(b) || b[j] >= 0x80 || nameByte[b[j]] != 1 || b[j] == ':' {
			return j, false
		}
		for j++; j < len(b) && nameASCII[b[j]]; j++ {
		}
		return j, true
	}
	end, ok = part(i)
	if ok && !ncName && end < len(b) && b[end] == ':' {
		prefix = end - i
		end, ok = part(end + 1)
	}
	if !ok || end >= len(b) || b[end] >= 0x80 || nameByte[b[end]] != 0 || end-i > d.MaxName {
		return 0, 0, false
	}
	return end, prefix, true
}

// isNameStart and isNameOnly are the non-ASCII parts of the NameStartChar and
// NameChar productions of XML 1.0 (Fifth Edition).
func isNameStart(r rune) bool {
	return r >= 0xC0 && r <= 0xD6 || r >= 0xD8 && r <= 0xF6 || r >= 0xF8 && r <= 0x2FF ||
		r >= 0x370 && r <= 0x37D || r >= 0x37F && r <= 0x1FFF || r >= 0x200C && r <= 0x200D ||
		r >= 0x2070 && r <= 0x218F || r >= 0x2C00 && r <= 0x2FEF || r >= 0x3001 && r <= 0xD7FF ||
		r >= 0xF900 && r <= 0xFDCF || r >= 0xFDF0 && r <= 0xFFFD || r >= 0x10000 && r <= 0xEFFFF
}

func isNameOnly(r rune) bool {
	return r == 0xB7 || r >= 0x300 && r <= 0x36F || r >= 0x203F && r <= 0x2040
}

func (d *Decoder) space(i int) int {
	for i < len(d.buf) && isSpace(d.buf[i]) {
		i++
	}
	return i
}

func (d *Decoder) startTag() (Token, error) {
	b := d.buf
	t := Token{Kind: StartTag, Start: d.pos, NameStart: d.pos + 1}
	end, prefix, err := d.name(t.NameStart, false)
	if err != nil {
		return t, err
	}
	t.NameEnd, t.Prefix = end, prefix
	d.attrs = d.attrs[:0]
	i := end
	for {
		j := d.space(i)
		if j >= len(b) {
			return t, d.short()
		}
		if b[j] == '>' {
			t.End = j + 1
			break
		}
		if b[j] == '/' {
			if j+1 >= len(b) {
				return t, d.short()
			}
			if b[j+1] != '>' {
				return t, d.fail("xml.syntax", j, `"/" not followed by ">"`)
			}
			t.End, t.SelfClosing = j+2, true
			break
		}
		if j == i {
			return t, d.fail("xml.syntax", j, "white space is missing before an attribute")
		}
		a := Attr{Name: j}
		if a.NameEnd, a.Prefix, err = d.name(j, false); err != nil {
			return t, err
		}
		j = d.space(a.NameEnd)
		if j >= len(b) {
			return t, d.short()
		}
		if b[j] != '=' {
			return t, d.fail("xml.syntax", j, `"=" is missing after an attribute name`)
		}
		j = d.space(j + 1)
		if j >= len(b) {
			return t, d.short()
		}
		q := b[j]
		if q != '"' && q != '\'' {
			return t, d.fail("xml.syntax", j, "an attribute value is not quoted")
		}
		a.Value = j + 1
		n := bytes.IndexByte(b[a.Value:], q)
		if n < 0 {
			return t, d.short()
		}
		a.ValueEnd = a.Value + n
		for k := a.Value; k < a.ValueEnd; {
			if k+8 <= a.ValueEnd && plain8(b[k:k+8]) {
				k += 8
				continue
			}
			switch textClass[b[k]] {
			case cPlain, cBracket:
				k++
			case cAmp:
				n, err := d.reference(k, a.ValueEnd)
				if err != nil {
					return t, err
				}
				k += n
			case cLt, cBad:
				return t, d.fail("xml.invalid-character", k, "a character an attribute value may not hold")
			default:
				n, err := d.high(k)
				if err != nil {
					return t, err
				}
				k += n
			}
		}
		if len(d.attrs) >= d.MaxAttrs {
			return t, d.limit("MaxXMLAttributes", d.MaxAttrs, a.Name)
		}
		d.attrs = append(d.attrs, a)
		i = a.ValueEnd + 1
	}

	// The tag is complete: apply it.
	if len(d.stack) == 0 {
		if d.rootSeen && !d.Fragment {
			return t, d.fail("xml.misplaced-content", t.Start, "a second root element")
		}
	}
	if len(d.stack) >= d.MaxDepth {
		return t, d.limit("MaxXMLDepth", d.MaxDepth, t.Start)
	}
	mark := len(d.binds)
	for _, a := range d.attrs {
		if err := d.declaration(a, mark); err != nil {
			return t, err
		}
	}
	if err := d.resolve(t.NameStart, t.Prefix, true); err != nil {
		return t, err
	}
	for i, a := range d.attrs {
		if err := d.resolve(a.Name, a.Prefix, false); err != nil {
			return t, err
		}
		for _, o := range d.attrs[:i] {
			if d.sameAttr(a, o) {
				return t, d.fail("xml.duplicate-attribute", a.Name, "an attribute appears twice")
			}
		}
	}
	d.rootSeen = true
	if t.SelfClosing {
		d.popPending, d.popTo = true, mark
	} else {
		d.stack = append(d.stack, frame{name: len(d.names), nameLen: t.NameEnd - t.NameStart, binds: mark, prefix: t.Prefix})
		d.names = append(d.names, b[t.NameStart:t.NameEnd]...)
	}
	return t, nil
}

func (d *Decoder) intern(b []byte) string {
	if s, ok := d.strs[string(b)]; ok {
		return s
	}
	s := string(b)
	// A stream may declare new namespaces without end; only so many are kept.
	if len(d.strs) < 1024 {
		d.strs[s] = s
	}
	return s
}

// declaration applies a namespace declaration (Namespaces in XML 1.0,
// section 3); other attributes are ignored.
func (d *Decoder) declaration(a Attr, mark int) error {
	name := d.buf[a.Name:a.NameEnd]
	var prefix []byte
	switch {
	case string(name) == "xmlns":
	case a.Prefix == 5 && string(name[:5]) == "xmlns":
		prefix = name[6:]
	default:
		return nil
	}
	d.tmp = AppendAttr(d.tmp[:0], d.buf[a.Value:a.ValueEnd])
	uri := d.intern(d.tmp)
	p := d.intern(prefix)
	if p == "xmlns" || (p == "xml") != (uri == XMLSpace) || uri == XMLNSSpace || p != "" && uri == "" {
		return d.fail("xml.invalid-namespace-declaration", a.Name, "a reserved or empty namespace binding")
	}
	if i, ok := d.index[p]; ok && i >= mark {
		return d.fail("xml.duplicate-attribute", a.Name, "a namespace is declared twice on one element")
	}
	d.Declare(p, uri)
	return nil
}

// resolve checks that the prefix of the name at i is bound.
func (d *Decoder) resolve(i, prefix int, element bool) error {
	if prefix == 0 {
		return nil
	}
	p := d.buf[i : i+prefix]
	if string(p) == "xmlns" {
		if element {
			return d.fail("xml.unbound-prefix", i, `the prefix "xmlns" cannot name an element`)
		}
		return nil
	}
	if d.binding(p) < 0 {
		return d.fail("xml.unbound-prefix", i, "an undeclared namespace prefix")
	}
	return nil
}

// sameAttr compares two attributes by written name and by expanded name.
func (d *Decoder) sameAttr(a, b Attr) bool {
	an, bn := d.buf[a.Name:a.NameEnd], d.buf[b.Name:b.NameEnd]
	if bytes.Equal(an, bn) {
		return true
	}
	if a.Prefix == 0 || b.Prefix == 0 || !bytes.Equal(an[a.Prefix:], bn[b.Prefix:]) {
		return false
	}
	x, ok1 := d.Lookup(an[:a.Prefix])
	y, ok2 := d.Lookup(bn[:b.Prefix])
	return ok1 && ok2 && x.URI == y.URI
}

func (d *Decoder) endTag() (Token, error) {
	b := d.buf
	t := Token{Kind: EndTag, Start: d.pos, NameStart: d.pos + 2}
	// The usual end tag is the open element's name, checked when it was opened,
	// and ">".
	if n := len(d.stack) - 1; n >= 0 {
		f := d.stack[n]
		if e := t.NameStart + f.nameLen; e < len(b) && b[e] == '>' && string(b[t.NameStart:e]) == string(d.names[f.name:f.name+f.nameLen]) {
			t.NameEnd, t.Prefix, t.End = e, f.prefix, e+1
			d.closeElement(n)
			return t, nil
		}
	}
	end, prefix, err := d.name(t.NameStart, false)
	if err != nil {
		return t, err
	}
	t.NameEnd, t.Prefix = end, prefix
	j := d.space(end)
	if j >= len(b) {
		return t, d.short()
	}
	if b[j] != '>' {
		return t, d.fail("xml.syntax", j, "an end tag is not closed")
	}
	t.End = j + 1
	n := len(d.stack) - 1
	if n < 0 || !bytes.Equal(d.names[d.stack[n].name:d.stack[n].name+d.stack[n].nameLen], b[t.NameStart:t.NameEnd]) {
		return t, d.fail("xml.mismatched-end-tag", t.Start, "an end tag does not match the open element")
	}
	d.closeElement(n)
	return t, nil
}

// closeElement leaves the innermost open element, which is d.stack[n].
func (d *Decoder) closeElement(n int) {
	d.popPending, d.popTo = true, d.stack[n].binds
	d.names = d.names[:d.stack[n].name]
	d.stack = d.stack[:n]
}

// find returns the offset of sep at or after from.
func (d *Decoder) find(from int, sep string) (int, error) {
	if from <= len(d.buf) {
		if n := bytes.Index(d.buf[from:], []byte(sep)); n >= 0 {
			return from + n, nil
		}
	}
	return 0, d.short()
}

func (d *Decoder) bang() (Token, error) {
	b := d.buf[d.pos:]
	switch {
	case bytes.HasPrefix(b, []byte("<!--")):
		i, err := d.find(d.pos+4, "--")
		if err != nil {
			return Token{}, err
		}
		if i+2 >= len(d.buf) {
			return Token{}, d.short()
		}
		if d.buf[i+2] != '>' {
			return Token{}, d.fail("xml.syntax", i, `"--" inside a comment`)
		}
		return Token{Kind: Comment, Start: d.pos, End: i + 3}, d.chars(d.pos+4, i)
	case bytes.HasPrefix(b, []byte("<![CDATA[")):
		if len(d.stack) == 0 && !d.Fragment {
			return Token{}, d.fail("xml.misplaced-content", d.pos, "a CDATA section outside the root element")
		}
		i, err := d.find(d.pos+9, "]]>")
		if err != nil {
			return Token{}, err
		}
		return Token{Kind: CDATA, Start: d.pos, End: i + 3}, d.chars(d.pos+9, i)
	case bytes.HasPrefix(b, []byte("<!DOCTYPE")), bytes.HasPrefix(b, []byte("<!ENTITY")):
		return Token{}, d.fail("xml.dtd-refused", d.pos, "document type declarations are not read")
	case len(b) < len("<![CDATA[") && !d.final:
		return Token{}, ErrShort
	}
	return Token{}, d.fail("xml.syntax", d.pos, "unknown markup")
}

func (d *Decoder) pi() (Token, error) {
	b := d.buf
	t := Token{Kind: PI, Start: d.pos, NameStart: d.pos + 2}
	end, _, err := d.name(t.NameStart, true)
	if err != nil {
		return t, err
	}
	t.NameEnd = end
	close_, err := d.find(end, "?>")
	if err != nil {
		return t, err
	}
	t.End = close_ + 2
	if end != close_ && !isSpace(b[end]) {
		return t, d.fail("xml.syntax", end, "white space is missing after a processing-instruction target")
	}
	if target := b[t.NameStart:end]; len(target) == 3 && bytes.EqualFold(target, []byte("xml")) {
		if string(target) != "xml" {
			return t, d.fail("xml.invalid-name", t.NameStart, `a processing instruction may not be named "xml"`)
		}
		if d.started || d.Fragment {
			return t, d.fail("xml.invalid-declaration", t.Start, "the XML declaration is not at the start")
		}
		t.Kind = XMLDecl
		return t, d.declarationSyntax(end, close_)
	}
	return t, d.chars(end, close_)
}

// declarationSyntax checks the XMLDecl production: version, then optionally
// encoding and standalone.
func (d *Decoder) declarationSyntax(i, end int) error {
	bad := func() error { return d.fail("xml.invalid-declaration", d.pos, "a malformed XML declaration") }
	stage := 0
	for {
		j := min(d.space(i), end)
		if j == end {
			break
		}
		if j == i {
			return bad()
		}
		eq := bytes.IndexByte(d.buf[j:end], '=')
		if eq < 0 {
			return bad()
		}
		name := string(bytes.TrimRight(d.buf[j:j+eq], " \t\r\n"))
		v := d.space(j + eq + 1)
		if v >= end || d.buf[v] != '"' && d.buf[v] != '\'' {
			return bad()
		}
		n := bytes.IndexByte(d.buf[v+1:end], d.buf[v])
		if n < 0 {
			return bad()
		}
		value := d.buf[v+1 : v+1+n]
		switch {
		case stage == 0 && name == "version":
			if len(value) < 3 || string(value[:2]) != "1." || len(bytes.Trim(value[2:], "0123456789")) > 0 {
				return bad()
			}
			stage = 1
		case stage == 1 && name == "encoding":
			switch {
			case bytes.EqualFold(value, []byte("utf-8")), bytes.EqualFold(value, []byte("utf-16")), bytes.EqualFold(value, []byte("us-ascii")):
			default:
				return d.fail("xml.unsupported-encoding", v, "only UTF-8 and UTF-16 are read")
			}
			stage = 2
		case (stage == 1 || stage == 2) && name == "standalone" && (string(value) == "yes" || string(value) == "no"):
			stage = 3
		default:
			return bad()
		}
		i = v + n + 2
	}
	if stage == 0 {
		return bad()
	}
	return nil
}

// ValidName reports whether s is a name of at most 1024 bytes, the default
// limit of what is read: a qualified name if qualified is set, and otherwise
// one without a colon (Namespaces in XML 1.0, section 4).
func ValidName(s string, qualified bool) bool {
	if s == "" || len(s) > 1024 {
		return false
	}
	first, colon := true, false // at the start of the name or of its local part
	for _, r := range s {
		switch {
		case r == ':':
			if !qualified || colon || first {
				return false
			}
			first, colon = true, true
			continue
		case r < 0x80:
			if c := nameByte[r]; c == 0 || first && c != 1 {
				return false
			}
		case r == utf8.RuneError || !isNameStart(r) && (first || !isNameOnly(r)):
			return false
		}
		first = false
	}
	return !first
}
