// Package xpath evaluates XPath 1.0 (W3C Recommendation of 16 November 1999)
// over an XML document held in memory, for the worksheet function that does and
// for the data bindings of documents.
// The document and the expression are both untrusted: their size is the
// caller's to bound, evaluation reports the work it does, and no string grows
// past a fixed length.
package xpath

import (
	"errors"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

var (
	errSyntax  = errors.New("xpath: not an expression of XPath 1.0")
	errType    = errors.New("xpath: the value is not a node-set")
	errTooLong = errors.New("xpath: the expression or a string it builds is too long")
)

type kind uint8

const (
	rootNode kind = iota
	elementNode
	attributeNode
	textNode
	commentNode
	piNode
)

// node is one node of the data model. Nodes are numbered in document order:
// an element, its attributes, then its children.
type node struct {
	kind   kind
	parent int32
	end    int32       // one past the last node inside this one
	name   string      // as written
	space  string      // namespace URI
	value  string      // of an attribute, text, comment or instruction
	src    markup.Node // the element, or the one that holds the attribute or text
	attr   markup.Name
}

func (n *node) local() string {
	if i := strings.IndexByte(n.name, ':'); i >= 0 {
		return n.name[i+1:]
	}
	return n.name
}

// Document is a parsed XML document.
type Document struct {
	nodes []node
	// prefixes are the declarations of the document element, which the
	// names in an expression are read against.
	prefixes map[string]string
}

// Parse reads an XML document. A document type declaration is refused.
func Parse(data []byte) (*Document, error) {
	x, err := markup.Parse(data)
	if err != nil {
		return nil, err
	}
	return FromNode(x.Root()), nil
}

// FromNode reads the document whose document element is root. The result does
// not follow later edits.
func FromNode(root markup.Node) *Document {
	d := &Document{nodes: []node{{kind: rootNode, parent: -1}}, prefixes: map[string]string{"xml": markup.XMLNamespace}}
	// The tree is walked without recursion: open holds the nodes whose
	// children are being added.
	type frame struct {
		next markup.Node
		at   int32
	}
	open := []frame{{root.Parent().FirstChild(), 0}}
	for len(open) > 0 {
		f := &open[len(open)-1]
		n := f.next
		if n.IsZero() {
			d.nodes[f.at].end = int32(len(d.nodes))
			open = open[:len(open)-1]
			continue
		}
		f.next = n.Next()
		parent := f.at
		switch n.Kind() {
		case markup.ElementNode:
			at := d.add(node{kind: elementNode, parent: parent, name: n.QName(), space: n.NamespaceURI(), src: n})
			for a := range n.Attrs() {
				if a.Name.Space == markup.XMLNSNamespace {
					if parent == 0 && a.Prefix != "" {
						d.prefixes[a.Name.Local] = a.Value
					}
					continue
				}
				name := a.Name.Local
				if a.Prefix != "" {
					name = a.Prefix + ":" + name
				}
				space, _ := n.LookupNamespace(a.Prefix)
				if a.Prefix == "" {
					space = ""
				}
				d.add(node{kind: attributeNode, parent: at, name: name, space: space, value: a.Value, src: n, attr: a.Name})
			}
			d.nodes[at].end = int32(len(d.nodes))
			open = append(open, frame{n.FirstChild(), at})
		case markup.TextNode, markup.CDATANode:
			// Text outside the document element is not part of the model,
			// and neighbouring runs are one node.
			if parent == 0 {
				continue
			}
			if last := &d.nodes[len(d.nodes)-1]; last.kind == textNode && last.parent == parent {
				last.value += n.Text()
			} else {
				d.add(node{kind: textNode, parent: parent, value: n.Text(), src: n.Parent()})
			}
		case markup.CommentNode:
			d.add(node{kind: commentNode, parent: parent, value: n.Text()})
		case markup.ProcInstNode:
			if !strings.EqualFold(n.QName(), "xml") {
				d.add(node{kind: piNode, parent: parent, name: n.QName(), value: n.Text()})
			}
		}
	}
	return d
}

func (d *Document) add(n node) int32 {
	at := int32(len(d.nodes))
	n.end = at + 1
	d.nodes = append(d.nodes, n)
	return at
}

// Select evaluates an expression whose value is a node-set and returns the
// string-value of each node, in document order. step is called with the work
// done as it goes, and may panic to stop the evaluation.
func (d *Document) Select(expr string, step func(int)) ([]string, error) {
	e, err := compile(expr)
	if err != nil {
		return nil, err
	}
	ev := &evaluation{d: d, step: step}
	v, err := ev.eval(e, context{node: 0, pos: 1, size: 1})
	if err != nil {
		return nil, err
	}
	set, ok := v.(nodeSet)
	if !ok {
		return nil, errType
	}
	out := make([]string, len(set))
	total := 0
	for i, n := range set {
		out[i] = ev.stringOf(n)
		if total += len(out[i]); total > maxTotal {
			return nil, errTooLong
		}
	}
	return out, nil
}

// Errors of [Document.Find].
var (
	ErrSyntax = errSyntax // the expression is malformed or uses an unknown prefix
	ErrType   = errType   // its value is not a node-set
)

// Ref is one node an expression selects.
type Ref struct {
	// Node is the element selected, or the element that holds the attribute
	// or text selected. It is zero for the root and other nodes.
	Node markup.Node
	// Attr names the attribute selected; it is zero otherwise.
	Attr  markup.Name
	Value string
}

// Find evaluates like [Document.Select] and says where each node is. A
// non-nil prefixes declares the namespaces of the names in the expression, in
// place of those of the document element.
func (d *Document) Find(expr string, prefixes map[string]string, step func(int)) ([]Ref, error) {
	e, err := compile(expr)
	if err != nil {
		return nil, err
	}
	if prefixes != nil {
		all := map[string]string{"xml": markup.XMLNamespace}
		for p, uri := range prefixes {
			all[p] = uri
		}
		d = &Document{nodes: d.nodes, prefixes: all}
	}
	ev := &evaluation{d: d, step: step}
	v, err := ev.eval(e, context{node: 0, pos: 1, size: 1})
	if err != nil {
		return nil, err
	}
	set, ok := v.(nodeSet)
	if !ok {
		return nil, errType
	}
	out := make([]Ref, len(set))
	total := 0
	for i, n := range set {
		x := &d.nodes[n]
		out[i] = Ref{Node: x.src, Attr: x.attr, Value: ev.stringOf(n)}
		if total += len(out[i].Value); total > maxTotal {
			return nil, errTooLong
		}
	}
	return out, nil
}
