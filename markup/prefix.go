package markup

// LookupPrefix returns a prefix bound to a namespace in the scope of an element,
// "" when it is the default namespace. A Strict declaration matches its
// Transitional equivalent. It is the reverse of [Node.LookupNamespace].
func (n Node) LookupPrefix(space string) (prefix string, ok bool) {
	space = Canonical(space)
	if space == XMLNamespace {
		return "xml", true
	}
	if n.i == 0 || space == "" {
		return "", false
	}
	d := n.d
	for i := n.i; i != 0; i = d.nodes[i].parent {
		for _, b := range d.decls[i] {
			if d.uris[b.ns].canonical != space {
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
