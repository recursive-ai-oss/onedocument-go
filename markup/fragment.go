package markup

import (
	"bytes"
	"maps"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/internal/xmltok"
)

// Rewrite says what [Node.AppendFragment] leaves out of a subtree and what it
// changes on the way. A nil function changes nothing. The functions are given
// nodes of the source, which is not edited.
type Rewrite struct {
	// Keep reports whether an element, with everything in it, is copied.
	Keep func(e Node) bool
	// Attr returns the value an attribute is to have, and false to leave it
	// out. It is not asked about namespace declarations.
	Attr func(e Node, a Attribute) (value string, keep bool)
	// Text returns what a text or CDATA node is to say.
	Text func(t Node) string
}

// AppendFragment appends the node, with everything below it, as XML that means
// the same inside the element into, which may belong to another document: the
// namespaces it took from its ancestors and that into does not give it are
// declared on it. Prefixes named by markup compatibility attributes
// (ECMA-376 Part 3) are declared too. A zero into declares every namespace the
// fragment uses. Nothing is renamed, and what is kept and unchanged is copied
// as written. The result can be given to [Node.AppendXML].
//
// A nil rw copies everything. To move the content of an element rather than the
// element, append its child nodes one after another.
func (n Node) AppendFragment(dst []byte, into Node, rw *Rewrite) ([]byte, error) {
	if n.i == 0 {
		return dst, errZero
	}
	if rw == nil {
		rw = &Rewrite{}
	}
	switch n.Kind() {
	case DocumentNode, DeclarationNode:
		return dst, n.d.invalid("a document is not a fragment")
	case ElementNode:
	default:
		return rw.appendLeaf(dst, n)
	}
	if rw.Keep != nil && !rw.Keep(n) {
		return dst, nil
	}
	// The functions are asked once per node: first pass notes what is kept and
	// which prefixes it takes from outside, the second writes.
	d := n.d
	tags := map[uint32][]byte{} // start tags that change
	dropped := map[uint32]bool{}
	outside := map[string]bool{}
	for i := n.i; i != 0; {
		e := n.at(i)
		if e.Kind() == ElementNode {
			if i != n.i && rw.Keep != nil && !rw.Keep(e) {
				dropped[i] = true
				i = n.afterSubtree(i)
				continue
			}
			tag, changed, err := rw.startTag(e)
			if err != nil {
				return dst, err
			}
			if changed {
				tags[i] = tag
			}
			e.prefixesUsed(tag, func(prefix string) {
				if _, ok := d.lookup(i, []byte(prefix), n.i); !ok && prefix != "xml" && prefix != "xmlns" {
					outside[prefix] = true
				}
			})
		}
		i = n.after(i)
	}
	var decls []byte
	for _, prefix := range slices.Sorted(maps.Keys(outside)) {
		ns, _ := d.lookup(d.nodes[n.i].parent, []byte(prefix), 0)
		now := d.uris[ns].written
		then, _ := into.LookupNamespace(prefix)
		if now == then || now == "" && prefix != "" {
			continue
		}
		decls = append(decls, " xmlns"...)
		if prefix != "" {
			decls = append(append(decls, ':'), prefix...)
		}
		decls = append(append(append(decls, '=', '"'), xmltok.AppendEscaped(nil, now, true)...), '"')
	}
	for i := n.i; ; {
		r := &d.nodes[i]
		switch {
		case dropped[i]:
		case r.kind == ElementNode:
			tag, ok := tags[i]
			if !ok {
				tag = n.at(i).startTag()
			}
			dst = append(dst, tag...)
			if i == n.i {
				dst = append(dst, decls...)
			}
			if r.first != 0 {
				dst = append(dst, '>')
				i = r.first
				continue
			}
			if r.flags&flagEmpty != 0 {
				dst = append(dst, "/>"...)
			} else {
				dst = n.at(i).appendEndTag(append(dst, '>'))
			}
		default:
			var err error
			if dst, err = rw.appendLeaf(dst, n.at(i)); err != nil {
				return dst, err
			}
		}
		for {
			if i == n.i {
				return dst, nil
			}
			if s := d.nodes[i].next; s != 0 {
				i = s
				break
			}
			i = d.nodes[i].parent
			dst = n.at(i).appendEndTag(dst)
		}
	}
}

// afterSubtree returns the node that follows i and everything in it, within n.
func (n Node) afterSubtree(i uint32) uint32 {
	for i != n.i {
		if s := n.d.nodes[i].next; s != 0 {
			return s
		}
		i = n.d.nodes[i].parent
	}
	return 0
}

func (rw *Rewrite) appendLeaf(dst []byte, n Node) ([]byte, error) {
	switch n.Kind() {
	case TextNode, CDATANode:
		if rw.Text != nil {
			if old, s := n.Text(), rw.Text(n); s != old {
				if !xmltok.ValidString(s) {
					return dst, n.d.invalid("the text holds characters XML cannot carry")
				}
				return xmltok.AppendEscaped(dst, s, false), nil
			}
		}
		if n.Kind() == TextNode {
			return appendRawText(dst, n.raw()), nil
		}
	}
	return append(dst, n.raw()...), nil
}

// startTag returns the start tag of e, without its closing ">" or "/>", as the
// rewrite wants it.
func (rw *Rewrite) startTag(e Node) (tag []byte, changed bool, err error) {
	tag = e.startTag()
	if rw.Attr == nil {
		return tag, false, nil
	}
	var out []byte
	done := 0 // of tag, when out is being built
	scanAttrs(tag, int(e.rec().nameLen), func(a attrSpan) bool {
		name := tag[a.name:a.nameEnd]
		prefix, _ := split(name)
		if string(name) == "xmlns" || string(prefix) == "xmlns" {
			return true
		}
		space, local := e.attrSpace(name)
		old := attrValue(tag[a.value:a.valueEnd])
		value, keep := rw.Attr(e, Attribute{Name{space, string(local)}, string(prefix), old})
		switch {
		case !keep:
			out = append(out, tag[done:a.lead]...)
			done = a.end
		case value != old:
			if !xmltok.ValidString(value) {
				err = e.d.invalid("the value holds characters XML cannot carry")
				return false
			}
			out = append(out, tag[done:a.value]...)
			escaped := xmltok.AppendEscaped(nil, value, true)
			if tag[a.value-1] == '\'' {
				escaped = bytes.ReplaceAll(escaped, []byte("'"), []byte("&apos;"))
			}
			out = append(out, escaped...)
			done = a.valueEnd
		}
		return true
	})
	if err != nil || done == 0 {
		return tag, false, err
	}
	return append(out, tag[done:]...), true, nil
}

// prefixesUsed calls use for every prefix that the element e, whose start tag
// is tag, depends on: of its name, "" included, of its attributes, and those
// named in the values of compatibility attributes.
func (e Node) prefixesUsed(tag []byte, use func(string)) {
	prefix, _ := split(e.name())
	use(string(prefix))
	choice := e.Is(CompatibilityNamespace, "Choice")
	scanAttrs(tag, int(e.rec().nameLen), func(a attrSpan) bool {
		name := tag[a.name:a.nameEnd]
		prefix, local := split(name)
		if string(name) == "xmlns" || string(prefix) == "xmlns" {
			return true
		}
		listed := choice && string(name) == "Requires"
		if prefix != nil {
			use(string(prefix))
			if space, _ := e.attrSpace(name); space == CompatibilityNamespace {
				switch string(local) {
				case "Ignorable", "MustUnderstand", "ProcessContent", "PreserveElements", "PreserveAttributes":
					listed = true
				}
			}
		}
		if listed {
			for _, token := range strings.Fields(attrValue(tag[a.value:a.valueEnd])) {
				token, _, _ = strings.Cut(token, ":")
				use(token)
			}
		}
		return true
	})
}
