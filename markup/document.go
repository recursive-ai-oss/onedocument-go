// Package markup reads and edits XML without losing any of it.
//
// A tree and back, byte for byte:
//
//	tree, err := markup.Parse([]byte(`<a x="1"/>`))
//	if err != nil {
//		return err
//	}
//	fmt.Println(string(tree.Bytes()))
//
// [Parse] builds a tree of [Node] values over the bytes of a part. The tree
// holds positions, not copies: names, attributes and text are read from the
// part when they are asked for. Editing rewrites only what changes, so unknown
// elements and attributes, namespace prefixes, white space, comments,
// mc:AlternateContent and extension lists come out exactly as they went in.
//
// [Reader] reads a large part front to back in bounded memory, and [Writer]
// produces one the same way.
//
// Parsing is strict XML 1.0 with namespaces, in UTF-8 or UTF-16. Document type
// declarations are refused. Errors are [diag.Error] or [diag.LimitError].
package markup

import (
	"bytes"
	"io"
	"iter"
	"strings"
	"sync"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/internal/xmltok"
)

type config struct {
	part     string
	lim      diag.Limits
	buffer   int
	fragment bool
}

// Option configures [Parse] and [NewReader].
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits; the default is the zero [diag.Limits].
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithPart names the part being read, for the locations of errors.
func WithPart(name string) Option { return option(func(c *config) { c.part = name }) }

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	c.lim = c.lim.WithDefaults()
	return c
}

// WithBufferSize sets how many bytes a [Reader] starts by buffering; the
// buffer grows when a token is longer. The default is 64 KiB and the least is
// 16. A source with a Len method that reports less than 64 KiB gets no more
// than it needs. [Parse] ignores it.
func WithBufferSize(n int) Option { return option(func(c *config) { c.buffer = max(n, 16) }) }

// WithFragment makes a [Reader] read element content rather than a document:
// text and any number of elements at the top level, and no XML declaration.
// [Parse] ignores it.
func WithFragment() Option { return option(func(c *config) { c.fragment = true }) }

// Kind is the kind of a [Node].
type Kind uint8

// The node kinds. The zero Kind is that of the zero Node.
const (
	DocumentNode Kind = iota + 1
	ElementNode
	TextNode
	CDATANode
	CommentNode
	ProcInstNode
	DeclarationNode // the XML declaration
)

const (
	flagDirty = 1 << iota // not a single run of source bytes any more
	flagEmpty             // written as an empty-element tag in the source
	flagDecls             // declares namespaces
)

// node is one entry of the node table. Offsets are into bufs[buf].
type node struct {
	parent, first, last, next, prev uint32
	buf                             uint32
	start, tagEnd, closeStart, end  uint32
	name                            uint32 // index into names
	kind                            Kind
	flags                           uint8
}

type uri struct{ written, canonical string }

// qname is a name as written, in one namespace. Nodes share them, so that
// reading a name neither scans nor allocates.
type qname struct {
	full  string
	colon int32  // where the colon is, or -1
	ns    uint32 // index into uris
	next  uint32 // the same name in another namespace, or 0
}

func (q *qname) prefix() string { return q.full[:max(q.colon, 0)] }

func (q *qname) local() string { return q.full[q.colon+1:] }

// maxSharedNames bounds the table that finds a name again. A part has a few
// hundred names at most; one that has more is hostile, and its further names
// are stored once for every node that bears them.
const maxSharedNames = 4096

type binding struct {
	prefix string
	ns     uint32
}

// Document is a parsed XML document. It may be read by several goroutines at
// once, but not while one of them edits it.
type Document struct {
	source   []byte // the input as given
	encoding xmltok.Encoding
	bom      int // length of the byte order mark in source
	bufs     [][]byte
	nodes    []node // nodes[0] is unused, nodes[1] is the document node
	uris     []uri  // uris[0] is "no namespace"
	uriIndex map[string]uint32
	names    []qname // names[0] is the empty name of nodes that have none
	index    map[string]uint32
	decls    map[uint32][]binding
	tags     map[uint32][]byte // rewritten start tags, without ">" or "/>"
	part     string
	lim      diag.Limits
	modified bool
	version  uint64
	retagged []uint32 // the elements whose attributes changed, in order
	indexes  sync.Map // of parents with many children: node to *nameIndex
}

// Parse reads an XML document. The data is retained and must not be changed
// while the Document is in use.
func Parse(data []byte, opts ...Option) (*Document, error) {
	c := newConfig(opts)
	if int64(len(data)) > c.lim.MaxPartSize || uint64(len(data)) >= 1<<31 {
		return nil, limits.Exceeded("MaxPartSize", c.lim.MaxPartSize, diag.Location{Part: c.part})
	}
	enc, bom := xmltok.Detect(data)
	text := data[bom:]
	switch enc {
	case xmltok.UTF32:
		return nil, diag.NewError(diag.ErrFormat, "xml.unsupported-encoding", diag.At(c.part, 0), "UTF-32 is not read")
	case xmltok.UTF16LE, xmltok.UTF16BE:
		u, bad, ok := xmltok.DecodeUTF16(text, enc)
		if !ok {
			return nil, diag.NewError(diag.ErrFormat, "xml.invalid-encoding", diag.At(c.part, int64(bom+bad)), "the bytes are not valid UTF-16")
		}
		text = u
	}
	d := &Document{source: data, encoding: enc, bom: bom, bufs: [][]byte{text}, part: c.part, lim: c.lim,
		uris: []uri{{}}, uriIndex: map[string]uint32{"": 0},
		names: make([]qname, 1, min(len(text)/128+1, 32)), index: map[string]uint32{}}
	// Markup has about one node for every "<", which sizes the table in one
	// step. A node takes four bytes of input or more in any real part, so a
	// part full of "<" inside comments cannot ask for more than that.
	d.nodes = make([]node, 2, min(bytes.Count(text, []byte("<"))+8, len(text)/4+8, d.lim.MaxXMLNodes+2))
	d.names[0].colon = -1
	d.nodes[1] = node{kind: DocumentNode, end: uint32(len(text))}
	dec := d.decoder(c.lim.MaxXMLDepth)
	dec.Reset(text, true)
	if err := d.build(dec, 0, 1); err != nil {
		return nil, d.sourceOffset(err)
	}
	return d, nil
}

// sourceOffset turns the offset of an error from the decoded text into one in
// the input.
func (d *Document) sourceOffset(err error) error {
	var loc *diag.Location
	switch e := err.(type) {
	case *diag.Error:
		loc = &e.Defect.Location
	case *diag.LimitError:
		loc = &e.Location
	}
	if loc != nil && loc.HasOffset {
		if d.encoding == xmltok.UTF8 {
			loc.Offset += int64(d.bom)
		} else {
			loc.Offset = int64(d.bom + xmltok.OffsetUTF16(d.bufs[0], int(loc.Offset)))
		}
	}
	return err
}

func (d *Document) decoder(maxDepth int) *xmltok.Decoder {
	return &xmltok.Decoder{Part: d.part, MaxDepth: maxDepth, MaxAttrs: d.lim.MaxXMLAttributes,
		MaxName: d.lim.MaxXMLNameLength, Canon: Canonical}
}

func (d *Document) uri(b xmltok.Binding) uint32 {
	i, ok := d.uriIndex[b.URI]
	if !ok {
		i = uint32(len(d.uris))
		d.uris = append(d.uris, uri{written: b.URI, canonical: b.Canon})
		d.uriIndex[b.URI] = i
	}
	return i
}

// intern returns the index in names of the name full in the namespace ns.
func (d *Document) intern(full []byte, ns uint32) uint32 {
	i, found := d.index[string(full)]
	for found {
		e := &d.names[i]
		if e.ns == ns {
			return i
		}
		if e.next == 0 {
			break
		}
		i = e.next
	}
	k := uint32(len(d.names))
	e := qname{full: string(full), ns: ns}
	e.colon = int32(strings.IndexByte(e.full, ':'))
	d.names = append(d.names, e)
	switch {
	case len(d.index) >= maxSharedNames:
	case found:
		d.names[i].next = k
	default:
		d.index[e.full] = k
	}
	return k
}

// MayContain reports whether an element or processing instruction whose local
// name is local may be anywhere in the document. False is certain: there is
// none, so a search for one can be left out. True promises nothing; it is also
// the answer for a document with very many different names.
func (d *Document) MayContain(local string) bool {
	if len(d.names) > maxSharedNames {
		return true
	}
	for i := range d.names {
		if d.names[i].local() == local {
			return true
		}
	}
	return false
}

// build appends the nodes of the decoder's input as children of parent. With
// parent 0 the nodes are left unattached, linked as siblings, for insertion.
func (d *Document) build(dec *xmltok.Decoder, buf, parent uint32) error {
	cur, lastTop := parent, uint32(0)
	// Most elements are in the namespace of the one before.
	lastURI, lastNS := "", uint32(0)
	add := func(n node) (uint32, error) {
		if len(d.nodes)-2 >= d.lim.MaxXMLNodes {
			return 0, &diag.LimitError{Limit: "MaxXMLNodes", Max: int64(d.lim.MaxXMLNodes), Location: diag.At(d.part, int64(n.start))}
		}
		i := uint32(len(d.nodes))
		n.parent, n.buf = cur, buf
		prev := lastTop
		if cur != 0 {
			prev = d.nodes[cur].last
		}
		n.prev = prev
		d.nodes = append(d.nodes, n)
		if prev != 0 {
			d.nodes[prev].next = i
		}
		if cur == 0 {
			lastTop = i
		} else {
			if d.nodes[cur].first == 0 {
				d.nodes[cur].first = i
			}
			d.nodes[cur].last = i
		}
		return i, nil
	}
	for {
		t, err := dec.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		n := node{start: uint32(t.Start), tagEnd: uint32(t.End), end: uint32(t.End)}
		switch t.Kind {
		case xmltok.EndTag:
			e := &d.nodes[cur]
			e.closeStart, e.end = uint32(t.Start), uint32(t.End)
			cur = e.parent
			continue
		case xmltok.StartTag:
			n.kind = ElementNode
			name := dec.Bytes()[t.NameStart:t.NameEnd]
			b, _ := dec.Lookup(name[:t.Prefix])
			if b.URI != lastURI {
				lastURI, lastNS = b.URI, d.uri(b)
			}
			n.name = d.intern(name, lastNS)
			declared := dec.Declared()
			if len(declared) > 0 {
				n.flags |= flagDecls
			}
			if t.SelfClosing {
				n.flags |= flagEmpty
				n.closeStart = n.end
			}
			i, err := add(n)
			if err != nil {
				return err
			}
			if len(declared) > 0 {
				list := make([]binding, len(declared))
				for k, b := range declared {
					list[k] = binding{b.Prefix, d.uri(b)}
				}
				if d.decls == nil {
					d.decls = map[uint32][]binding{}
				}
				d.decls[i] = list
			}
			if !t.SelfClosing {
				cur = i
			}
			continue
		case xmltok.Text:
			n.kind = TextNode
		case xmltok.CDATA:
			n.kind = CDATANode
		case xmltok.Comment:
			n.kind = CommentNode
		case xmltok.PI:
			n.kind, n.name = ProcInstNode, d.intern(dec.Bytes()[t.NameStart:t.NameEnd], 0)
		case xmltok.XMLDecl:
			n.kind = DeclarationNode
		}
		if _, err := add(n); err != nil {
			return err
		}
	}
}

// Root returns the document element.
func (d *Document) Root() Node { return d.Node().FirstElement() }

// Node returns the document node, whose children are the root element and
// whatever surrounds it.
func (d *Document) Node() Node {
	if d == nil {
		return Node{}
	}
	return Node{d, 1}
}

// Modified reports whether the document has been edited.
func (d *Document) Modified() bool { return d.modified }

// Version returns a number that grows with every edit, so that what is derived
// from the document can be cached and checked. It is zero for a document that
// has not been edited.
func (d *Document) Version() uint64 { return d.version }

// Mark is a point in the edit history of a document. The zero Mark is before
// its first element.
type Mark struct{ nodes, retagged int }

// Since returns the elements created after m and those whose attributes
// changed after it, whether or not they are still in the tree, with the mark of
// now. An element may be yielded more than once. It lets an index of elements
// be kept up to date without walking the document again.
func (d *Document) Since(m Mark) (iter.Seq[Node], Mark) {
	now := Mark{len(d.nodes), len(d.retagged)}
	first := max(m.nodes, 2)
	var changed []uint32
	if m.nodes != 0 {
		changed = d.retagged[m.retagged:now.retagged]
	}
	return func(yield func(Node) bool) {
		for i := first; i < now.nodes; i++ {
			if d.nodes[i].kind == ElementNode && !yield(Node{d, uint32(i)}) {
				return
			}
		}
		for _, i := range changed {
			if int(i) < first && !yield(Node{d, i}) {
				return
			}
		}
	}, now
}

// Bytes returns the document. An unedited document returns the input itself,
// which must not be modified. An edited one is returned in the encoding and
// with the byte order mark of the input.
func (d *Document) Bytes() []byte {
	if !d.modified {
		return d.source
	}
	text := Node{d, 1}.AppendTo(nil)
	switch d.encoding {
	case xmltok.UTF16LE, xmltok.UTF16BE:
		return xmltok.EncodeUTF16(bytes.Clone(d.source[:d.bom]), text, d.encoding)
	}
	if d.bom > 0 {
		return append(bytes.Clone(d.source[:d.bom]), text...)
	}
	return text
}

// WriteTo writes [Document.Bytes] to w.
func (d *Document) WriteTo(w io.Writer) (int64, error) {
	n, err := w.Write(d.Bytes())
	return int64(n), err
}
