package markup

import (
	"iter"
	"slices"
)

// Consumer reads markup as an application that understands some namespaces,
// applying Markup Compatibility and Extensibility (ECMA-376 Part 3). It only
// reads: nothing is removed from the tree.
type Consumer struct {
	// Understands reports whether the application understands a namespace,
	// given in its Transitional form. Nil means that none is understood. The
	// XML and Markup Compatibility namespaces are always understood.
	Understands func(namespace string) bool
}

func (c Consumer) knows(ns string) bool {
	return ns == "" || ns == XMLNamespace || ns == CompatibilityNamespace || c.Understands != nil && c.Understands(Canonical(ns))
}

// listed calls found for every token of the Markup Compatibility attribute attr
// that is in scope at n, until it returns true.
func listed(n Node, attr string, found func(at Node, token []byte) bool) bool {
	for ; n.Kind() == ElementNode; n = n.Parent() {
		v, ok := n.Attr(CompatibilityNamespace, attr)
		if !ok {
			continue
		}
		for token := range fields(v) {
			if found(n, []byte(token)) {
				return true
			}
		}
	}
	return false
}

// fields splits a list at XML white space.
func fields(s string) iter.Seq[string] {
	return func(yield func(string) bool) {
		start := -1
		for i := 0; i <= len(s); i++ {
			if i < len(s) && !isSpace(s[i]) {
				if start < 0 {
					start = i
				}
				continue
			}
			if start >= 0 && !yield(s[start:i]) {
				return
			}
			start = -1
		}
	}
}

func (c Consumer) ignorable(n Node) bool { return c.ignorableNamespace(n, n.NamespaceURI()) }

// ignorableNamespace reports whether ns is declared ignorable at n (section
// 7.2).
func (c Consumer) ignorableNamespace(n Node, ns string) bool {
	return listed(n, "Ignorable", func(at Node, prefix []byte) bool {
		uri, ok := at.LookupNamespace(string(prefix))
		return ok && uri == ns
	})
}

// processContent reports whether the children of the ignored element n are to
// be processed in its place (section 7.3).
func (c Consumer) processContent(n Node) bool {
	ns, local := n.NamespaceURI(), n.LocalName()
	return listed(n, "ProcessContent", func(at Node, token []byte) bool {
		prefix, name := split(token)
		uri, ok := at.LookupNamespace(string(prefix))
		return ok && uri == ns && (string(name) == "*" || string(name) == local)
	})
}

// choose returns the branch of an AlternateContent element that applies
// (sections 7.5 to 7.7), or the zero Node.
func (c Consumer) choose(alt Node) Node {
	for b := range alt.Elements() {
		switch {
		case b.Is(CompatibilityNamespace, "Choice"):
			requires, _ := b.Attr("", "Requires")
			ok, any_ := true, false
			for prefix := range fields(requires) {
				uri, bound := b.LookupNamespace(prefix)
				any_ = true
				ok = ok && bound && c.knows(uri)
			}
			if ok && any_ {
				return b
			}
		case b.Is(CompatibilityNamespace, "Fallback"):
			return b
		}
	}
	return Node{}
}

// walk visits the child nodes of n as the consumer sees them. replaced is
// called for each element whose own tags the consumer reads past: an
// AlternateContent, the branch taken from it, and an ignored element whose
// content is processed.
func (c Consumer) walk(n Node, replaced func(Node), visit func(Node) bool) bool {
	// An explicit stack of the next node to visit at each level.
	stack := []Node{n.FirstChild()}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		if e.IsZero() {
			stack = stack[:len(stack)-1]
			continue
		}
		stack[len(stack)-1] = e.Next()
		switch {
		case e.Kind() != ElementNode:
			if !visit(e) {
				return false
			}
		case e.Is(CompatibilityNamespace, "AlternateContent"):
			replaced(e)
			if branch := c.choose(e); !branch.IsZero() {
				replaced(branch)
				stack = append(stack, branch.FirstChild())
			}
		case !c.knows(e.NamespaceURI()) && c.ignorable(e):
			if c.processContent(e) {
				replaced(e)
				stack = append(stack, e.FirstChild())
			}
		default:
			if !visit(e) {
				return false
			}
		}
	}
	return true
}

// Nodes iterates over the child nodes of n as the consumer sees them:
// AlternateContent is replaced by the content of the branch that applies, and
// ignorable elements of namespaces that are not understood are left out, or
// replaced by their content where ProcessContent says so. Elements that are
// neither understood nor ignorable are included.
func (c Consumer) Nodes(n Node) iter.Seq[Node] {
	return func(yield func(Node) bool) { c.walk(n, func(Node) {}, yield) }
}

// Children is [Consumer.Nodes] for the elements only.
func (c Consumer) Children(n Node) iter.Seq[Node] {
	return func(yield func(Node) bool) {
		c.walk(n, func(Node) {}, func(e Node) bool { return e.Kind() != ElementNode || yield(e) })
	}
}

// Attrs iterates over the attributes of an element as the consumer sees them:
// without namespace declarations, Markup Compatibility attributes, and
// ignorable attributes of namespaces that are not understood.
func (c Consumer) Attrs(n Node) iter.Seq[Attribute] {
	return func(yield func(Attribute) bool) {
		for a := range n.Attrs() {
			switch ns := a.Name.Space; {
			case ns == XMLNSNamespace || ns == CompatibilityNamespace:
				continue
			case !c.knows(ns):
				written, _ := n.LookupNamespace(a.Prefix)
				if c.ignorableNamespace(n, written) {
					continue
				}
			}
			if !yield(a) {
				return
			}
		}
	}
}

// MustUnderstand returns, sorted, the namespaces that the markup the consumer
// reads from n downwards declares it must understand (section 7.4) and that it
// does not. A result that is not empty means the content should be refused.
func (c Consumer) MustUnderstand(n Node) []string {
	var missing []string
	require := func(e Node) {
		v, ok := e.Attr(CompatibilityNamespace, "MustUnderstand")
		if !ok {
			return
		}
		for prefix := range fields(v) {
			if uri, ok := e.LookupNamespace(prefix); ok && !c.knows(uri) && !slices.Contains(missing, uri) {
				missing = append(missing, uri)
			}
		}
	}
	pending := []Node{n}
	for len(pending) > 0 {
		e := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		require(e)
		c.walk(e, require, func(child Node) bool {
			if child.Kind() == ElementNode {
				pending = append(pending, child)
			}
			return true
		})
	}
	slices.Sort(missing)
	return missing
}
