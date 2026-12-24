package markup

import (
	"bytes"
	"iter"
	"strings"

	"recursiveai.org/go/onedocument/internal/xmltok"
)

// Node is a place in a [Document]: an element, a run of text, a comment and so
// on. It is a small value that can be copied and compared, and that typed views
// can embed. The zero Node stands for "nothing": its navigation methods return
// the zero Node and its accessors return zero values, so lookups can be chained
// without checks.
type Node struct {
	d *Document
	i uint32
}

// IsZero reports whether n is the zero Node.
func (n Node) IsZero() bool { return n.i == 0 }

// Document returns the document n belongs to, or nil.
func (n Node) Document() *Document { return n.d }

// Kind returns the kind of the node.
func (n Node) Kind() Kind {
	if n.i == 0 {
		return 0
	}
	return n.d.nodes[n.i].kind
}

func (n Node) at(i uint32) Node {
	if i == 0 {
		return Node{}
	}
	return Node{n.d, i}
}

func (n Node) rec() node {
	if n.i == 0 {
		return node{}
	}
	return n.d.nodes[n.i]
}

// Parent returns the parent; the parent of the root element is the document
// node.
func (n Node) Parent() Node { return n.at(n.rec().parent) }

// FirstChild returns the first child node of any kind.
func (n Node) FirstChild() Node { return n.at(n.rec().first) }

// LastChild returns the last child node of any kind.
func (n Node) LastChild() Node { return n.at(n.rec().last) }

// Next returns the following sibling of any kind.
func (n Node) Next() Node { return n.at(n.rec().next) }

// Prev returns the preceding sibling of any kind.
func (n Node) Prev() Node { return n.at(n.rec().prev) }

func (n Node) element(i uint32, back bool) Node {
	for i != 0 && n.d.nodes[i].kind != ElementNode {
		if back {
			i = n.d.nodes[i].prev
		} else {
			i = n.d.nodes[i].next
		}
	}
	return n.at(i)
}

// FirstElement returns the first child element.
func (n Node) FirstElement() Node { return n.element(n.rec().first, false) }

// NextElement returns the following sibling element.
func (n Node) NextElement() Node { return n.element(n.rec().next, false) }

// PrevElement returns the preceding sibling element.
func (n Node) PrevElement() Node { return n.element(n.rec().prev, true) }

// Child returns the first child element with the given namespace and local
// name.
func (n Node) Child(space, local string) Node {
	seen := 0
	for c := n.FirstElement(); !c.IsZero(); c = c.NextElement() {
		if c.Is(space, local) {
			return c
		}
		if seen++; seen == wide {
			return n.at(n.d.childrenByName(n)[Name{Canonical(space), local}])
		}
	}
	return Node{}
}

// wide is how many children [Node.Child] looks at one by one before it indexes
// them by name. Looking up a name that a parent of many children does not have,
// once for each child, would otherwise take the square of their number.
const wide = 64

type nameIndex struct {
	version uint64
	first   map[Name]uint32
}

// childrenByName returns the first child element of each name. It is kept until
// the document changes. Reads may run concurrently, hence the sync.Map.
func (d *Document) childrenByName(n Node) map[Name]uint32 {
	if v, ok := d.indexes.Load(n.i); ok {
		if x := v.(*nameIndex); x.version == d.version {
			return x.first
		}
	}
	x := &nameIndex{d.version, map[Name]uint32{}}
	for c := n.FirstElement(); !c.IsZero(); c = c.NextElement() {
		if name := c.Name(); x.first[name] == 0 {
			x.first[name] = c.i
		}
	}
	d.indexes.Store(n.i, x)
	return x.first
}

// Elements iterates over the child elements. The element being visited may be
// removed during the iteration.
func (n Node) Elements() iter.Seq[Node] {
	return func(yield func(Node) bool) {
		for c := n.FirstElement(); !c.IsZero(); {
			next := c.NextElement()
			if !yield(c) {
				return
			}
			c = next
		}
	}
}

// Descendants iterates over the elements below n in document order. The tree
// must not be edited during the iteration.
func (n Node) Descendants() iter.Seq[Node] {
	return func(yield func(Node) bool) {
		for i := n.after(n.i); i != 0; i = n.after(i) {
			if n.d.nodes[i].kind == ElementNode && !yield(n.at(i)) {
				return
			}
		}
	}
}

// after returns the node that follows i in document order within n, or 0.
func (n Node) after(i uint32) uint32 {
	if i == 0 {
		return 0
	}
	if f := n.d.nodes[i].first; f != 0 {
		return f
	}
	for i != n.i {
		if s := n.d.nodes[i].next; s != 0 {
			return s
		}
		i = n.d.nodes[i].parent
	}
	return 0
}

// name returns the qualified name of an element or the target of a processing
// instruction, as written.
func (n Node) name() []byte {
	r := n.rec()
	var from uint32
	switch r.kind {
	case ElementNode:
		from = r.start + 1
	case ProcInstNode:
		from = r.start + 2
	default:
		return nil
	}
	return n.d.bufs[r.buf][from : from+uint32(len(n.d.names[r.name].full))]
}

// named returns the entry of the node's name; that of a node without a name is
// empty.
func (n Node) named() *qname {
	if n.i == 0 {
		return &qname{colon: -1}
	}
	return &n.d.names[n.d.nodes[n.i].name]
}

func split(name []byte) (prefix, local []byte) {
	if i := bytes.IndexByte(name, ':'); i >= 0 {
		return name[:i], name[i+1:]
	}
	return nil, name
}

// QName returns the name of an element as written, with its prefix, or the
// target of a processing instruction.
func (n Node) QName() string { return n.named().full }

// Prefix returns the namespace prefix of an element as written.
func (n Node) Prefix() string {
	return n.named().prefix()
}

// LocalName returns the local name of an element.
func (n Node) LocalName() string {
	return n.named().local()
}

// NamespaceURI returns the namespace of an element as declared, which for a
// Strict document is the Strict URI.
func (n Node) NamespaceURI() string {
	if n.i == 0 {
		return ""
	}
	return n.d.uris[n.named().ns].written
}

// Name returns the name of an element, with Strict namespaces reported as
// Transitional.
func (n Node) Name() Name {
	if n.Kind() != ElementNode {
		return Name{}
	}
	e := n.named()
	return Name{n.d.uris[e.ns].canonical, e.local()}
}

// Is reports whether n is an element with the given namespace and local name. A
// Strict namespace matches its Transitional equivalent. It does not allocate.
func (n Node) Is(space, local string) bool {
	if n.Kind() != ElementNode {
		return false
	}
	e := n.named()
	return e.local() == local && n.d.uris[e.ns].canonical == Canonical(space)
}

// Edited reports whether the node, or anything below it, has been changed
// since it was parsed or inserted.
func (n Node) Edited() bool { return n.i != 0 && n.rec().flags&flagDirty != 0 }

// Offset returns the offset in bytes at which the node starts in the input, or
// -1 for a node that was inserted. A byte order mark counts. For input in
// UTF-16 the offset is in its UTF-8 form, without the mark.
func (n Node) Offset() int64 {
	start, _, ok := n.Span()
	if !ok {
		return -1
	}
	return start
}

// Span returns where the node was in the input, as offsets like those of
// [Node.Offset]: its first byte and the byte after its last. Edits do not move
// them. ok is false for a node that was inserted and for the zero Node.
func (n Node) Span() (start, end int64, ok bool) {
	if n.i == 0 || n.rec().buf != 0 {
		return 0, 0, false
	}
	var bom int64
	if n.d.encoding == xmltok.UTF8 {
		bom = int64(n.d.bom)
	}
	return bom + int64(n.rec().start), bom + int64(n.rec().end), true
}

// SelfClosing reports whether n is an element written as an empty-element tag.
func (n Node) SelfClosing() bool {
	return n.Kind() == ElementNode && n.rec().flags&flagEmpty != 0 && n.rec().first == 0
}

// InnerXML returns a copy of what is inside the node, as UTF-8 and as written:
// the content of an element or of the document, the characters of a text node
// with their references, what is between the delimiters of a CDATA section or
// comment, and the data of a processing instruction.
func (n Node) InnerXML() []byte {
	r := n.rec()
	switch r.kind {
	case ElementNode, DocumentNode:
		var out []byte
		for c := n.FirstChild(); !c.IsZero(); c = c.Next() {
			if c.Kind() == TextNode {
				out = appendRawText(out, c.raw())
			} else {
				out = c.AppendTo(out)
			}
		}
		return out
	case TextNode:
		return bytes.Clone(n.raw())
	case CDATANode:
		raw := n.raw()
		return bytes.Clone(raw[len("<![CDATA[") : len(raw)-len("]]>")])
	case CommentNode:
		raw := n.raw()
		return bytes.Clone(raw[len("<!--") : len(raw)-len("-->")])
	case ProcInstNode, DeclarationNode:
		raw := n.raw()
		from := len("<?") + len(n.named().full)
		if r.kind == DeclarationNode {
			from = len("<?xml")
		}
		return bytes.Clone(bytes.TrimLeft(raw[from:len(raw)-len("?>")], " \t\r\n"))
	}
	return nil
}

// raw returns the source bytes of a node that is not an element.
func (n Node) raw() []byte {
	r := n.rec()
	return n.d.bufs[r.buf][r.start:r.end]
}

// startTag returns the start tag of an element without its closing ">" or "/>".
func (n Node) startTag() []byte {
	if t, ok := n.d.tags[n.i]; ok {
		return t
	}
	r := n.rec()
	end := r.tagEnd - 1
	if r.flags&flagEmpty != 0 {
		end--
	}
	return n.d.bufs[r.buf][r.start:end]
}

// attrSpan is an attribute within a start tag: lead is where the white space
// before it begins, and end is past its closing quote.
type attrSpan struct {
	lead, name, nameEnd, value, valueEnd, end int
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// scanAttrs walks the attributes of a start tag that has already been parsed.
func scanAttrs(tag []byte, nameLen int, visit func(attrSpan) bool) {
	i := 1 + nameLen
	for {
		a := attrSpan{lead: i}
		for i < len(tag) && isSpace(tag[i]) {
			i++
		}
		if i >= len(tag) {
			return
		}
		a.name = i
		for tag[i] != '=' && !isSpace(tag[i]) {
			i++
		}
		a.nameEnd = i
		for tag[i] != '"' && tag[i] != '\'' {
			i++
		}
		q := tag[i]
		a.value = i + 1
		a.valueEnd = a.value + bytes.IndexByte(tag[a.value:], q)
		a.end = a.valueEnd + 1
		i = a.end
		if !visit(a) {
			return
		}
	}
}

// lookup resolves a namespace prefix in the scope of element i. It stops after
// the element stop.
func (d *Document) lookup(i uint32, prefix []byte, stop uint32) (uint32, bool) {
	for ; i != 0; i = d.nodes[i].parent {
		if d.nodes[i].flags&flagDecls != 0 {
			for _, b := range d.decls[i] {
				if b.prefix == string(prefix) {
					return b.ns, true
				}
			}
		}
		if i == stop {
			break
		}
	}
	return 0, false
}

// attrSpace returns the canonical namespace of an attribute of element n with
// the given qualified name, and its local name.
func (n Node) attrSpace(name []byte) (space string, local []byte) {
	prefix, local := split(name)
	switch {
	case prefix == nil && string(local) == "xmlns", string(prefix) == "xmlns":
		return XMLNSNamespace, local
	case prefix == nil:
		return "", local
	case string(prefix) == "xml":
		return XMLNamespace, local
	}
	ns, _ := n.d.lookup(n.i, prefix, 0)
	return n.d.uris[ns].canonical, local
}

// findAttr locates an attribute by expanded name.
func (n Node) findAttr(space, local string) (tag []byte, at attrSpan, ok bool) {
	if n.Kind() != ElementNode {
		return nil, attrSpan{}, false
	}
	tag = n.startTag()
	nameLen := len(n.named().full)
	// Most elements asked have no attributes at all.
	if len(tag) <= 1+nameLen {
		return tag, attrSpan{}, false
	}
	space = Canonical(space)
	scanAttrs(tag, nameLen, func(a attrSpan) bool {
		name := tag[a.name:a.nameEnd]
		if !bytes.HasSuffix(name, []byte(local)) {
			return true
		}
		// An attribute of no namespace is nearly always written without a
		// prefix, which says as much without a look at what is declared.
		if space == "" && local != "xmlns" {
			if k := len(name) - len(local); k == 0 {
				at, ok = a, true
				return false
			} else if name[k-1] != ':' {
				return true
			}
		}
		if s, l := n.attrSpace(name); s == space && string(l) == local {
			at, ok = a, true
		}
		return !ok
	})
	return tag, at, ok
}

func attrValue(raw []byte) string {
	if xmltok.NeedsAttr(raw) {
		return string(xmltok.AppendAttr(nil, raw))
	}
	return string(raw)
}

// Attr returns the value of an attribute. An unprefixed attribute is in no
// namespace (space ""), even on an element that is in one. The attribute
// declaring a namespace prefix p is (XMLNSNamespace, p).
func (n Node) Attr(space, local string) (value string, ok bool) {
	tag, a, ok := n.findAttr(space, local)
	if !ok {
		return "", false
	}
	return attrValue(tag[a.value:a.valueEnd]), true
}

// RawAttr returns an attribute value as written, its references undecoded, and
// the quote around it. The slice must not be modified.
func (n Node) RawAttr(space, local string) (raw []byte, quote byte, ok bool) {
	tag, a, ok := n.findAttr(space, local)
	if !ok {
		return nil, 0, false
	}
	return tag[a.value:a.valueEnd:a.valueEnd], tag[a.value-1], true
}

// Attribute is one attribute of an element.
type Attribute struct {
	Name   Name
	Prefix string // as written
	Value  string
}

// Attrs iterates over the attributes of an element in the order written,
// namespace declarations included.
func (n Node) Attrs() iter.Seq[Attribute] {
	return func(yield func(Attribute) bool) {
		if n.Kind() != ElementNode {
			return
		}
		tag := n.startTag()
		scanAttrs(tag, len(n.named().full), func(a attrSpan) bool {
			prefix, _ := split(tag[a.name:a.nameEnd])
			space, local := n.attrSpace(tag[a.name:a.nameEnd])
			return yield(Attribute{Name{space, string(local)}, string(prefix), attrValue(tag[a.value:a.valueEnd])})
		})
	}
}

// LookupNamespace returns the namespace bound to a prefix in the scope of an
// element, as declared; "" is the default namespace.
func (n Node) LookupNamespace(prefix string) (uri string, ok bool) {
	if prefix == "xml" {
		return XMLNamespace, true
	}
	if n.i == 0 {
		return "", false
	}
	ns, ok := n.d.lookup(n.i, []byte(prefix), 0)
	if !ok {
		return "", false
	}
	return n.d.uris[ns].written, true
}

// appendText appends the value of a text or CDATA node.
func (n Node) appendText(dst []byte) []byte {
	r := n.rec()
	raw := n.d.bufs[r.buf][r.start:r.end]
	switch r.kind {
	case TextNode:
		return xmltok.AppendText(dst, raw)
	case CDATANode:
		return xmltok.AppendLines(dst, raw[len("<![CDATA["):len(raw)-len("]]>")])
	}
	return dst
}

// Text returns the character data of a text or CDATA node, or of all the text
// below an element, with references decoded. For a comment it is the comment,
// and for a processing instruction its data. Line ends are normalised to line
// feeds in all of them (XML 1.0, 2.11); [Node.XML] gives the bytes as written.
func (n Node) Text() string {
	switch n.Kind() {
	case TextNode:
		if raw := n.raw(); !xmltok.NeedsText(raw) {
			return string(raw)
		}
		return string(n.appendText(nil))
	case CDATANode:
		return string(n.appendText(nil))
	case CommentNode:
		r := n.rec()
		return string(xmltok.AppendLines(nil, n.d.bufs[r.buf][r.start+4:r.end-3]))
	case ProcInstNode:
		r := n.rec()
		data := n.d.bufs[r.buf][r.start+2+uint32(len(n.named().full)) : r.end-2]
		return strings.TrimLeft(string(xmltok.AppendLines(nil, data)), " \t\n")
	case ElementNode, DocumentNode:
		// The common case of one text child needs one allocation.
		if f := n.rec().first; f == n.rec().last {
			if c := n.at(f); c.Kind() == TextNode {
				return c.Text()
			}
		}
		var out []byte
		for i := n.after(n.i); i != 0; i = n.after(i) {
			out = n.at(i).appendText(out)
		}
		return string(out)
	}
	return ""
}

// AppendTo appends the node, with everything below it, as UTF-8 XML. Prefixes
// declared by ancestors are not redeclared.
func (n Node) AppendTo(dst []byte) []byte {
	if n.i == 0 {
		return dst
	}
	d := n.d
	for i := n.i; ; {
		r := &d.nodes[i]
		switch {
		case r.kind == TextNode:
			dst = appendRawText(dst, d.bufs[r.buf][r.start:r.end])
		case r.flags&flagDirty == 0:
			dst = append(dst, d.bufs[r.buf][r.start:r.end]...)
		case r.kind == ElementNode:
			dst = append(dst, n.at(i).startTag()...)
			switch {
			case r.first != 0:
				dst = append(dst, '>')
				i = r.first
				continue
			case r.flags&flagEmpty != 0:
				dst = append(dst, "/>"...)
			default:
				dst = append(dst, '>')
				dst = n.at(i).appendEndTag(dst)
			}
		case r.first != 0: // the document node
			i = r.first
			continue
		}
		// Move to the next sibling, closing the elements that end here.
		for {
			if i == n.i {
				return dst
			}
			if s := d.nodes[i].next; s != 0 {
				i = s
				break
			}
			i = d.nodes[i].parent
			if d.nodes[i].kind == ElementNode {
				dst = n.at(i).appendEndTag(dst)
			}
		}
	}
}

// appendRawText appends character data as it is, except that where an edit has
// brought "]]" and ">" together the ">" is escaped (XML 1.0, 2.4).
func appendRawText(dst, raw []byte) []byte {
	switch {
	case bytes.HasSuffix(dst, []byte("]]")) && bytes.HasPrefix(raw, []byte(">")):
		dst, raw = append(dst, "&gt;"...), raw[1:]
	case bytes.HasSuffix(dst, []byte("]")) && bytes.HasPrefix(raw, []byte("]>")):
		dst, raw = append(dst, "]&gt;"...), raw[2:]
	}
	return append(dst, raw...)
}

func (n Node) appendEndTag(dst []byte) []byte {
	r := n.rec()
	if r.flags&flagEmpty == 0 {
		return append(dst, n.d.bufs[r.buf][r.closeStart:r.end]...)
	}
	return append(append(append(dst, "</"...), n.name()...), '>')
}

// XML returns a copy of the node as [Node.AppendTo] writes it.
func (n Node) XML() []byte { return n.AppendTo(nil) }
