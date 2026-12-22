package markup

import (
	"bytes"
	"errors"
	"maps"
	"slices"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/xmltok"
)

func (d *Document) invalid(msg string) error {
	return diag.NewError(diag.ErrInvalid, "xml.invalid-edit", diag.Location{Part: d.part}, msg)
}

var errZero = diag.NewError(diag.ErrInvalid, "xml.invalid-edit", diag.Location{}, "the node does not exist")

// touch records that node i and everything containing it has changed.
func (d *Document) touch(i uint32) {
	d.modified = true
	d.version++
	for ; i != 0 && d.nodes[i].flags&flagDirty == 0; i = d.nodes[i].parent {
		d.nodes[i].flags |= flagDirty
	}
}

// setTag replaces the start tag of element i.
func (d *Document) setTag(i uint32, tag []byte) {
	if d.tags == nil {
		d.tags = map[uint32][]byte{}
	}
	d.tags[i] = tag
	d.touch(i)
}

// SetAttr sets an attribute of an element, keeping the position and quoting of
// one that is already there and adding a new one at the end. A namespaced
// attribute needs a prefix for its namespace to be in scope. The namespace
// declaration (XMLNSNamespace, prefix) may be added but not changed.
func (n Node) SetAttr(space, local, value string) error {
	if n.Kind() != ElementNode {
		return errZero
	}
	d := n.d
	if !xmltok.ValidString(value) {
		return d.invalid("the value holds characters XML cannot carry")
	}
	if space == XMLNSNamespace {
		return n.declare(local, value)
	}
	tag, a, ok := n.findAttr(space, local)
	if ok {
		if attrValue(tag[a.value:a.valueEnd]) == value {
			return nil
		}
		out := slices.Clone(tag[:a.value])
		out = xmltok.AppendEscaped(out, value, true)
		if tag[a.value-1] == '\'' {
			out = append(out[:a.value], bytes.ReplaceAll(out[a.value:], []byte("'"), []byte("&apos;"))...)
		}
		d.setTag(n.i, append(out, tag[a.valueEnd:]...))
		return nil
	}
	if !validLocal(local) {
		return d.invalid("not an attribute name: " + local)
	}
	name := local
	switch space = Canonical(space); space {
	case "":
		if local == "xmlns" {
			return d.invalid("the default namespace cannot be changed")
		}
	case XMLNamespace:
		name = "xml:" + local
	default:
		prefix, ok := n.prefixFor(space)
		if !ok {
			return d.invalid("no prefix is declared for the namespace " + space)
		}
		name = prefix + ":" + local
	}
	if len(name) > d.lim.MaxXMLNameLength {
		return d.invalid("the attribute name is too long")
	}
	return n.addAttr(name, value)
}

func (n Node) addAttr(name, value string) error {
	d := n.d
	tag := n.startTag()
	count := 0
	scanAttrs(tag, int(n.rec().nameLen), func(attrSpan) bool { count++; return true })
	if count >= d.lim.MaxXMLAttributes {
		return &diag.LimitError{Limit: "MaxXMLAttributes", Max: int64(d.lim.MaxXMLAttributes), Location: diag.Location{Part: d.part}}
	}
	// Keep any white space before "/>" after the new attribute.
	end := len(tag)
	for end > 0 && isSpace(tag[end-1]) {
		end--
	}
	out := append(slices.Clone(tag[:end]), ' ')
	out = append(append(out, name...), '=', '"')
	out = append(xmltok.AppendEscaped(out, value, true), '"')
	d.setTag(n.i, append(out, tag[end:]...))
	return nil
}

// validLocal accepts the names this package is willing to create: ASCII
// letters, digits, "_", "-" and ".", not starting with a digit or punctuation,
// and any non-ASCII name the parser would accept.
func validLocal(s string) bool {
	if s == "" {
		return false
	}
	var dec xmltok.Decoder
	b := []byte("<" + s + "/>")
	dec.Reset(b, true)
	t, err := dec.Next()
	return err == nil && t.NameEnd-t.NameStart == len(s) && t.Prefix == 0 && t.End == len(b)
}

// prefixFor returns a prefix bound to the canonical namespace in the scope of n.
func (n Node) prefixFor(space string) (string, bool) {
	d := n.d
	for i := n.i; i != 0; i = d.nodes[i].parent {
		for _, b := range d.decls[i] {
			if b.prefix == "" || d.uris[b.ns].canonical != space {
				continue
			}
			// The prefix must not have been bound to something else nearer.
			if ns, _ := d.lookup(n.i, []byte(b.prefix), 0); ns == b.ns {
				return b.prefix, true
			}
		}
	}
	return "", false
}

// declare adds a namespace declaration to an element.
func (n Node) declare(prefix, uriValue string) error {
	d := n.d
	if old, ok := n.Attr(XMLNSNamespace, prefix); ok {
		if old == uriValue {
			return nil
		}
		return d.invalid("a namespace declaration cannot be changed")
	}
	if !validLocal(prefix) || prefix == "xmlns" || prefix == "xml" || uriValue == "" ||
		uriValue == XMLNamespace || uriValue == XMLNSNamespace {
		return d.invalid("not a namespace declaration that can be added")
	}
	// Rebinding a prefix would change the meaning of the content that uses it.
	if old, ok := n.LookupNamespace(prefix); ok && old != uriValue {
		return d.invalid("the prefix is already bound to another namespace")
	}
	if err := n.addAttr("xmlns:"+prefix, uriValue); err != nil {
		return err
	}
	ns := d.uri(xmltok.Binding{URI: uriValue, Canon: Canonical(uriValue)})
	if d.decls == nil {
		d.decls = map[uint32][]binding{}
	}
	d.decls[n.i] = append(slices.Clone(d.decls[n.i]), binding{prefix, ns})
	d.nodes[n.i].flags |= flagDecls
	return nil
}

// RemoveAttr removes an attribute and reports whether it was there. Namespace
// declarations are not removed.
func (n Node) RemoveAttr(space, local string) bool {
	if space == XMLNSNamespace {
		return false
	}
	tag, a, ok := n.findAttr(space, local)
	if ok {
		n.d.setTag(n.i, append(slices.Clone(tag[:a.lead]), tag[a.end:]...))
	}
	return ok
}

// unlink detaches node i from its parent.
func (d *Document) unlink(i uint32) {
	n := &d.nodes[i]
	p := n.parent
	if p == 0 {
		return
	}
	d.touch(p)
	if n.prev != 0 {
		d.nodes[n.prev].next = n.next
	} else {
		d.nodes[p].first = n.next
	}
	if n.next != 0 {
		d.nodes[n.next].prev = n.prev
	} else {
		d.nodes[p].last = n.prev
	}
	n.parent, n.prev, n.next = 0, 0, 0
}

// link attaches the detached node i to parent p before node before, or last.
func (d *Document) link(i, p, before uint32) {
	n := &d.nodes[i]
	n.parent, n.next = p, before
	if before != 0 {
		n.prev = d.nodes[before].prev
		d.nodes[before].prev = i
	} else {
		n.prev = d.nodes[p].last
		d.nodes[p].last = i
	}
	if n.prev != 0 {
		d.nodes[n.prev].next = i
	} else {
		d.nodes[p].first = i
	}
	d.touch(p)
}

// Remove detaches the node from the tree. The handle stays valid for reading.
// The root element cannot be removed.
func (n Node) Remove() error {
	if n.i == 0 || n.rec().parent == 0 {
		return errZero
	}
	if n.Kind() == ElementNode && n.Parent().Kind() == DocumentNode {
		return n.d.invalid("the root element cannot be removed")
	}
	n.d.unlink(n.i)
	return nil
}

// SetText replaces the content of an element, or of a text or CDATA node, with
// character data. Set xml:space="preserve" where significant white space needs
// it.
func (n Node) SetText(s string) error {
	k := n.Kind()
	if k != ElementNode && k != TextNode && k != CDATANode {
		return errZero
	}
	d := n.d
	if !xmltok.ValidString(s) {
		return d.invalid("the text holds characters XML cannot carry")
	}
	raw := xmltok.AppendEscaped(nil, s, false)
	buf := uint32(len(d.bufs))
	text := node{kind: TextNode, buf: buf, end: uint32(len(raw)), tagEnd: uint32(len(raw))}
	if k != ElementNode {
		old := d.nodes[n.i]
		text.parent, text.prev, text.next = old.parent, old.prev, old.next
		d.bufs = append(d.bufs, raw)
		d.nodes[n.i] = text
		d.touch(old.parent)
		return nil
	}
	for c := d.nodes[n.i].first; c != 0; c = d.nodes[n.i].first {
		d.unlink(c)
	}
	d.touch(n.i)
	if len(raw) == 0 {
		return nil
	}
	d.bufs = append(d.bufs, raw)
	d.nodes = append(d.nodes, text)
	d.link(uint32(len(d.nodes)-1), n.i, 0)
	return nil
}

func (d *Document) depth(i uint32) int {
	depth := 0
	for ; i != 0; i = d.nodes[i].parent {
		if d.nodes[i].kind == ElementNode {
			depth++
		}
	}
	return depth
}

// parseInto parses a fragment as content of the element or document node p and
// returns its top-level nodes, not yet linked. On failure the document is
// unchanged.
func (d *Document) parseInto(p uint32, fragment []byte) (top []uint32, err error) {
	room := d.lim.MaxXMLDepth - d.depth(p)
	if room <= 0 {
		return nil, &diag.LimitError{Limit: "MaxXMLDepth", Max: int64(d.lim.MaxXMLDepth), Location: diag.Location{Part: d.part}}
	}
	if int64(len(fragment)) > d.lim.MaxPartSize {
		return nil, &diag.LimitError{Limit: "MaxPartSize", Max: d.lim.MaxPartSize, Location: diag.Location{Part: d.part}}
	}
	dec := d.decoder(room)
	dec.Fragment = true
	fragment = slices.Clone(fragment)
	dec.Reset(fragment, true)
	var chain []uint32
	for i := p; i != 0; i = d.nodes[i].parent {
		chain = append(chain, i)
	}
	inScope := map[string]uint32{}
	for _, i := range slices.Backward(chain) {
		for _, b := range d.decls[i] {
			inScope[b.prefix] = b.ns
		}
	}
	for _, prefix := range slices.Sorted(maps.Keys(inScope)) {
		dec.Declare(prefix, d.uris[inScope[prefix]].written)
	}
	first, buf := len(d.nodes), uint32(len(d.bufs))
	d.bufs = append(d.bufs, fragment)
	if err := d.build(dec, buf, 0); err != nil {
		d.discard(first)
		d.bufs = d.bufs[:buf]
		if errors.Is(err, diag.ErrLimit) {
			return nil, err
		}
		// The cause is described, not wrapped: the fault is in the call, not
		// in the input that was read.
		return nil, d.invalid("the XML fragment cannot be inserted: " + err.Error())
	}
	if first < len(d.nodes) {
		for i := uint32(first); i != 0; i = d.nodes[i].next {
			top = append(top, i)
		}
	}
	return top, nil
}

// discard drops the nodes parsed since the node table had mark entries.
func (d *Document) discard(mark int) {
	for i := mark; i < len(d.nodes); i++ {
		delete(d.decls, uint32(i))
	}
	d.nodes = d.nodes[:mark]
}

// insert parses fragment and links it into p before the node before, returning
// the first node inserted. replaced is a node that the fragment takes the place
// of.
func (d *Document) insert(p, before, replaced uint32, fragment string) (Node, error) {
	mark := len(d.nodes)
	top, err := d.parseInto(p, []byte(fragment))
	if err != nil {
		return Node{}, err
	}
	if d.nodes[p].kind == DocumentNode {
		elements := 0
		for _, i := range top {
			switch k := d.nodes[i].kind; {
			case k == ElementNode:
				elements++
			case k == CDATANode, k == TextNode && !xmltok.IsSpace(Node{d, i}.appendText(nil)):
				elements = 2
			}
		}
		want := 0
		if replaced != 0 && d.nodes[replaced].kind == ElementNode {
			want = 1
		}
		if elements != want {
			d.discard(mark)
			return Node{}, d.invalid("a document has exactly one root element and no text outside it")
		}
	}
	if len(top) > 0 && before != replaced && d.nodes[before].kind == DeclarationNode {
		d.discard(mark)
		return Node{}, d.invalid("nothing can precede the XML declaration")
	}
	for _, i := range top {
		d.nodes[i].next, d.nodes[i].prev = 0, 0
		d.link(i, p, before)
	}
	if replaced != 0 {
		d.unlink(replaced)
	}
	if len(top) == 0 {
		return Node{}, nil
	}
	return Node{d, top[0]}, nil
}

func (n Node) container() error {
	if k := n.Kind(); k != ElementNode && k != DocumentNode {
		return errZero
	}
	return nil
}

func (n Node) child() error {
	if n.i == 0 || n.rec().parent == 0 {
		return errZero
	}
	return nil
}

// AppendXML parses a fragment of XML content and adds it after the last child.
// Prefixes must be declared in the fragment or be in scope where it lands. It
// returns the first node added. On error the document is unchanged.
func (n Node) AppendXML(fragment string) (Node, error) {
	if err := n.container(); err != nil {
		return Node{}, err
	}
	return n.d.insert(n.i, 0, 0, fragment)
}

// PrependXML is [Node.AppendXML] before the first child.
func (n Node) PrependXML(fragment string) (Node, error) {
	if err := n.container(); err != nil {
		return Node{}, err
	}
	return n.d.insert(n.i, n.rec().first, 0, fragment)
}

// InsertXMLBefore is [Node.AppendXML] as siblings before n.
func (n Node) InsertXMLBefore(fragment string) (Node, error) {
	if err := n.child(); err != nil {
		return Node{}, err
	}
	return n.d.insert(n.rec().parent, n.i, 0, fragment)
}

// InsertXMLAfter is [Node.AppendXML] as siblings after n.
func (n Node) InsertXMLAfter(fragment string) (Node, error) {
	if err := n.child(); err != nil {
		return Node{}, err
	}
	return n.d.insert(n.rec().parent, n.rec().next, 0, fragment)
}

// ReplaceXML puts a fragment in the place of n.
func (n Node) ReplaceXML(fragment string) (Node, error) {
	if err := n.child(); err != nil {
		return Node{}, err
	}
	return n.d.insert(n.rec().parent, n.i, n.i, fragment)
}

// canMove checks that c means the same below the element p as it does now:
// every prefix its content takes from its ancestors resolves alike there.
func (d *Document) canMove(c Node, p uint32) error {
	if c.d != d || c.i == 0 {
		return d.invalid("the node is not of this document")
	}
	if c.rec().parent != 0 && c.Parent().Kind() == DocumentNode && c.Kind() == ElementNode {
		return d.invalid("the root element cannot be moved")
	}
	if d.nodes[p].kind != ElementNode {
		return d.invalid("nodes can only be moved into elements")
	}
	for i := p; i != 0; i = d.nodes[i].parent {
		if i == c.i {
			return d.invalid("a node cannot be moved into itself")
		}
	}
	height := 0
	for i := c.i; i != 0; i = c.after(i) {
		e := c.at(i)
		if e.Kind() != ElementNode {
			continue
		}
		depth := 1
		for j := i; j != c.i; j = d.nodes[j].parent {
			depth++
		}
		height = max(height, depth)
		check := func(prefix []byte) error {
			if _, ok := d.lookup(i, prefix, c.i); ok || string(prefix) == "xml" || string(prefix) == "xmlns" {
				return nil
			}
			now, _ := d.lookup(d.nodes[c.i].parent, prefix, 0)
			then, _ := d.lookup(p, prefix, 0)
			if d.uris[now].written != d.uris[then].written {
				return d.invalid("the prefix " + string(prefix) + " means something else there")
			}
			return nil
		}
		prefix, _ := split(e.name())
		err := check(prefix)
		tag := e.startTag()
		scanAttrs(tag, int(e.rec().nameLen), func(a attrSpan) bool {
			if prefix, _ := split(tag[a.name:a.nameEnd]); prefix != nil && err == nil {
				err = check(prefix)
			}
			return err == nil
		})
		if err != nil {
			return err
		}
	}
	if d.depth(p)+height > d.lim.MaxXMLDepth {
		return &diag.LimitError{Limit: "MaxXMLDepth", Max: int64(d.lim.MaxXMLDepth), Location: diag.Location{Part: d.part}}
	}
	return nil
}

func (d *Document) move(c Node, p, before uint32) error {
	if err := d.canMove(c, p); err != nil {
		return err
	}
	if before == c.i {
		return nil
	}
	d.unlink(c.i)
	d.link(c.i, p, before)
	return nil
}

// AppendChild moves c, a node of the same document, to be the last child of n.
// It fails if a namespace prefix used by c would change its meaning.
func (n Node) AppendChild(c Node) error {
	if n.Kind() != ElementNode {
		return errZero
	}
	return n.d.move(c, n.i, 0)
}

// InsertBefore moves c to be the sibling before n.
func (n Node) InsertBefore(c Node) error {
	if err := n.child(); err != nil {
		return err
	}
	return n.d.move(c, n.rec().parent, n.i)
}

// InsertAfter moves c to be the sibling after n.
func (n Node) InsertAfter(c Node) error {
	if err := n.child(); err != nil {
		return err
	}
	next := n.rec().next
	if next == c.i {
		return nil
	}
	return n.d.move(c, n.rec().parent, next)
}

// Unwrap removes an element but keeps its children in its place.
func (n Node) Unwrap() error {
	if n.Kind() != ElementNode || n.Parent().Kind() != ElementNode {
		return errZero
	}
	d, p := n.d, n.rec().parent
	for c := n.FirstChild(); !c.IsZero(); c = c.Next() {
		if err := d.canMove(c, p); err != nil {
			return err
		}
	}
	for c := n.rec().first; c != 0; c = d.nodes[n.i].first {
		d.unlink(c)
		d.link(c, p, n.i)
	}
	d.unlink(n.i)
	return nil
}
