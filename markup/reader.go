package markup

import (
	"bytes"
	"io"
	"iter"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/internal/xmltok"
)

// Event is what a [Reader] has just read.
type Event uint8

// The events. An empty-element tag gives a StartElement and then an EndElement.
const (
	StartElement Event = iota + 1
	EndElement
	CharData // text or a CDATA section
	Comment
	ProcInst
	Declaration // the XML declaration
)

const firstBuffer = 64 << 10

// Reader reads XML front to back without building a tree, for parts too large
// to hold as one. Memory is bounded by the largest token and the open elements,
// and reading elements and attributes allocates nothing.
//
// The byte slices it returns are valid until the next call of Next, Skip or
// Element.
type Reader struct {
	src      io.Reader
	data     []byte // the input of a Reader over memory, which has no src
	cfg      config
	dec      xmltok.Decoder
	buf      []byte
	n        int // bytes of buf holding input
	eof      bool
	started  bool
	err      error
	tok      xmltok.Token
	event    Event
	pendEnd  bool // the EndElement of an empty-element tag is due
	scratch  []byte
	captured []byte
}

// NewReader returns a Reader of src.
func NewReader(src io.Reader, opts ...Option) *Reader {
	r := &Reader{src: src, cfg: newConfig(opts)}
	r.dec = xmltok.Decoder{Part: r.cfg.part, MaxDepth: r.cfg.lim.MaxXMLDepth, MaxAttrs: r.cfg.lim.MaxXMLAttributes,
		MaxName: r.cfg.lim.MaxXMLNameLength, Canon: Canonical, Fragment: r.cfg.fragment}
	return r
}

// NewBytesReader returns a Reader of a document already in memory. UTF-8 input
// is read where it is, without a copy, so data must not be changed while the
// Reader is in use; the slices the Reader returns are then slices of data
// wherever nothing had to be decoded.
func NewBytesReader(data []byte, opts ...Option) *Reader {
	r := NewReader(nil, opts...)
	r.data = data
	return r
}

func (r *Reader) fill() {
	for r.n < len(r.buf) && !r.eof {
		n, err := r.src.Read(r.buf[r.n:])
		r.n += n
		if err == io.EOF {
			r.eof = true
		} else if err != nil {
			r.err, r.eof = err, true
		}
	}
}

// start reads the first block and sets up transcoding if it is UTF-16.
func (r *Reader) start() {
	r.started = true
	if r.src == nil {
		if int64(len(r.data)) > r.cfg.lim.MaxPartSize {
			r.err = limits.Exceeded("MaxPartSize", r.cfg.lim.MaxPartSize, diag.Location{Part: r.cfg.part})
			return
		}
		if enc, _ := xmltok.Detect(r.data); enc == xmltok.UTF8 {
			r.buf, r.n, r.eof = r.data, len(r.data), true
		} else {
			r.src = bytes.NewReader(r.data)
		}
	}
	if r.src != nil {
		size := r.cfg.buffer
		if size == 0 {
			size = firstBuffer
			// A source that says how much is left needs no more than that, and
			// one byte to find its end. Most parts of a package are small.
			if s, ok := r.src.(interface{ Len() int }); ok {
				size = max(min(size, s.Len()+1), 512)
			}
		}
		r.buf = make([]byte, size)
		r.fill()
	}
	if r.err != nil {
		return
	}
	enc, bom := xmltok.Detect(r.buf[:r.n])
	switch enc {
	case xmltok.UTF32:
		r.err = diag.NewError(diag.ErrFormat, "xml.unsupported-encoding", diag.At(r.cfg.part, 0), "UTF-32 is not read")
		return
	case xmltok.UTF16LE, xmltok.UTF16BE:
		head := append([]byte(nil), r.buf[bom:r.n]...)
		var src io.Reader = &prefixed{head, r.src}
		if r.eof {
			src = &prefixed{head, nil}
		}
		r.src = xmltok.NewUTF16Reader(src, enc, diag.NewError(diag.ErrFormat, "xml.invalid-encoding",
			diag.Location{Part: r.cfg.part}, "the bytes are not valid UTF-16"))
		r.n, r.eof = 0, false
		r.fill()
	}
	r.dec.Reset(r.buf[:r.n], r.eof)
}

// prefixed reads head and then rest, which may be nil.
type prefixed struct {
	head []byte
	rest io.Reader
}

func (p *prefixed) Read(b []byte) (int, error) {
	if len(p.head) > 0 {
		n := copy(b, p.head)
		p.head = p.head[n:]
		return n, nil
	}
	if p.rest == nil {
		return 0, io.EOF
	}
	return p.rest.Read(b)
}

// more brings further input behind the bytes not yet consumed.
func (r *Reader) more() error {
	pos := r.dec.Pos()
	if pos == 0 && r.n == len(r.buf) {
		max := r.cfg.lim.MaxPartSize
		if int64(len(r.buf)) >= max {
			return limits.Exceeded("MaxPartSize", max, diag.At(r.cfg.part, r.dec.Offset(0)))
		}
		grown := make([]byte, min(int64(2*len(r.buf)), max))
		copy(grown, r.buf[:r.n])
		r.buf = grown
	} else {
		r.n = copy(r.buf, r.buf[pos:r.n])
	}
	r.fill()
	r.dec.Buffer(r.buf[:r.n], r.eof)
	return r.err
}

// Next reads the next event. It returns io.EOF after the end of a well-formed
// document; any other error is permanent.
func (r *Reader) Next() (Event, error) {
	if !r.started {
		r.start()
	}
	if r.err != nil {
		return 0, r.err
	}
	if r.pendEnd {
		r.pendEnd, r.event = false, EndElement
		return EndElement, nil
	}
	for {
		tok, err := r.dec.Next()
		if err == xmltok.ErrShort {
			if err := r.more(); err != nil {
				r.err = err
				return 0, err
			}
			continue
		}
		if err != nil {
			r.err, r.event = err, 0
			return 0, err
		}
		r.tok = tok
		switch tok.Kind {
		case xmltok.StartTag:
			r.event, r.pendEnd = StartElement, tok.SelfClosing
		case xmltok.EndTag:
			r.event = EndElement
		case xmltok.Text, xmltok.CDATA:
			r.event = CharData
		case xmltok.Comment:
			r.event = Comment
		case xmltok.PI:
			r.event = ProcInst
		case xmltok.XMLDecl:
			r.event = Declaration
		}
		return r.event, nil
	}
}

func (r *Reader) name() (prefix, local []byte) {
	if r.event != StartElement && r.event != EndElement && r.event != ProcInst {
		return nil, nil
	}
	return split(r.dec.Bytes()[r.tok.NameStart:r.tok.NameEnd])
}

// Space returns the namespace of the current element, Strict namespaces
// reported as Transitional.
func (r *Reader) Space() string {
	if r.event != StartElement && r.event != EndElement {
		return ""
	}
	prefix, _ := r.name()
	b, _ := r.dec.Lookup(prefix)
	return b.Canon
}

// Local returns the local name of the current element, or the target of a
// processing instruction.
func (r *Reader) Local() []byte {
	_, local := r.name()
	return local
}

// Is reports whether the current element has the given namespace and local
// name.
func (r *Reader) Is(space, local string) bool {
	_, l := r.name()
	return string(l) == local && r.Space() == Canonical(space)
}

// Depth returns the number of elements open, counting the current one at both
// its start and its end.
func (r *Reader) Depth() int {
	d := r.dec.Depth()
	if r.event == EndElement && !r.pendEnd || r.event == StartElement && r.tok.SelfClosing {
		return d + 1
	}
	return d
}

// Offset returns the offset in bytes of the current token, as [Node.Offset]
// does.
func (r *Reader) Offset() int64 { return r.dec.Offset(r.tok.Start) }

// QName returns the name of the current element as written, with its prefix,
// or the target of a processing instruction.
func (r *Reader) QName() []byte {
	if r.event != StartElement && r.event != EndElement && r.event != ProcInst {
		return nil
	}
	return r.dec.Bytes()[r.tok.NameStart:r.tok.NameEnd]
}

// SelfClosing reports whether the current element is written as an
// empty-element tag. Such a tag gives both events, with the same [Reader.Raw].
func (r *Reader) SelfClosing() bool {
	return (r.event == StartElement || r.event == EndElement) && r.tok.SelfClosing
}

// IsCDATA reports whether the current character data is a CDATA section.
func (r *Reader) IsCDATA() bool { return r.event == CharData && r.tok.Kind == xmltok.CDATA }

// Attrs iterates over the attributes of the current start element in the order
// written, namespace declarations included, giving each name as written and its
// decoded value. The slices are valid until the next step of the iteration.
func (r *Reader) Attrs() iter.Seq2[[]byte, []byte] {
	return func(yield func([]byte, []byte) bool) {
		if r.event != StartElement {
			return
		}
		b := r.dec.Bytes()
		for _, a := range r.dec.Attrs() {
			value := b[a.Value:a.ValueEnd]
			if xmltok.NeedsAttr(value) {
				r.scratch = xmltok.AppendAttr(r.scratch[:0], value)
				value = r.scratch
			}
			if !yield(b[a.Name:a.NameEnd], value) {
				return
			}
		}
	}
}

// Raw returns the bytes of the current token.
func (r *Reader) Raw() []byte {
	if r.event == 0 {
		return nil
	}
	return r.dec.Bytes()[r.tok.Start:r.tok.End]
}

// Attr returns the value of an attribute of the current start element.
func (r *Reader) Attr(space, local string) (value []byte, ok bool) {
	if r.event != StartElement {
		return nil, false
	}
	space = Canonical(space)
	b := r.dec.Bytes()
	for _, a := range r.dec.Attrs() {
		name := b[a.Name:a.NameEnd]
		prefix, l := split(name)
		if string(l) != local {
			continue
		}
		var s string
		switch {
		case prefix == nil && string(l) == "xmlns", string(prefix) == "xmlns":
			s = XMLNSNamespace
		case prefix != nil:
			bound, _ := r.dec.Lookup(prefix)
			s = bound.Canon
		}
		if s != space {
			continue
		}
		raw := b[a.Value:a.ValueEnd]
		if xmltok.NeedsAttr(raw) {
			r.scratch = xmltok.AppendAttr(r.scratch[:0], raw)
			return r.scratch, true
		}
		return raw, true
	}
	return nil, false
}

// Text returns the value of the current character data.
func (r *Reader) Text() []byte {
	if r.event != CharData {
		return nil
	}
	raw := r.Raw()
	if r.tok.Kind == xmltok.CDATA {
		r.scratch = xmltok.AppendLines(r.scratch[:0], raw[len("<![CDATA["):len(raw)-len("]]>")])
		return r.scratch
	}
	if xmltok.NeedsText(raw) {
		r.scratch = xmltok.AppendText(r.scratch[:0], raw)
		return r.scratch
	}
	return raw
}

// consume reads to the end of the current element, passing every token to
// visit.
func (r *Reader) consume(visit func([]byte)) error {
	if r.event != StartElement {
		return diag.NewError(diag.ErrInvalid, "xml.invalid-call", diag.Location{Part: r.cfg.part}, "there is no element to read")
	}
	if r.tok.SelfClosing {
		_, err := r.Next()
		return err
	}
	depth := r.Depth()
	for {
		ev, err := r.Next()
		if err != nil {
			return err
		}
		// The end of an empty element repeats its tag, which is visited once.
		if visit != nil && !(ev == EndElement && r.tok.SelfClosing) {
			visit(r.Raw())
		}
		if ev == EndElement && r.Depth() == depth {
			return nil
		}
	}
}

// Skip reads past the rest of the element just started.
func (r *Reader) Skip() error { return r.consume(nil) }

// Element reads the element just started, with everything in it, into a tree of
// its own, in which the namespaces in scope here are declared by the document
// node rather than written. Use it for the parts of a stream that need more
// than one pass.
func (r *Reader) Element() (Node, error) {
	if r.event != StartElement {
		return Node{}, r.consume(nil)
	}
	scope := append([]xmltok.Binding(nil), r.dec.InScope()...)
	r.captured = append(r.captured[:0], r.Raw()...)
	tooLarge := false
	if err := r.consume(func(raw []byte) {
		if tooLarge = tooLarge || int64(len(r.captured)+len(raw)) > r.cfg.lim.MaxPartSize; !tooLarge {
			r.captured = append(r.captured, raw...)
		}
	}); err != nil {
		return Node{}, err
	}
	if tooLarge {
		return Node{}, limits.Exceeded("MaxPartSize", r.cfg.lim.MaxPartSize, diag.Location{Part: r.cfg.part})
	}
	d := &Document{part: r.cfg.part, lim: r.cfg.lim, uris: []uri{{}}, uriIndex: map[string]uint32{"": 0},
		names: []qname{{colon: -1}}, index: map[string]uint32{}}
	text := append([]byte(nil), r.captured...)
	d.source, d.bufs = text, [][]byte{text}
	d.nodes = []node{{}, {kind: DocumentNode, end: uint32(len(text)), flags: flagDecls}}
	dec := d.decoder(r.cfg.lim.MaxXMLDepth)
	dec.Fragment = true
	dec.Reset(text, true)
	outer := map[string]uint32{}
	for _, b := range scope {
		outer[b.Prefix] = d.uri(b)
		if b.Prefix != "xml" {
			dec.Declare(b.Prefix, b.URI)
		}
	}
	list := make([]binding, 0, len(outer))
	for _, b := range scope {
		if ns, ok := outer[b.Prefix]; ok {
			list = append(list, binding{b.Prefix, ns})
			delete(outer, b.Prefix)
		}
	}
	d.decls = map[uint32][]binding{1: list}
	if err := d.build(dec, 0, 1); err != nil {
		return Node{}, err
	}
	return d.Root(), nil
}
