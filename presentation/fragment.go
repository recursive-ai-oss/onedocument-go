package presentation

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

var fragmentPrefixes = [...]struct{ prefix, ns string }{{"p", nsP}, {"a", nsA}, {"r", nsR}}

// qualify makes one element, written with the usual prefixes p, a and r, mean
// the same inside scope, whatever that document calls its namespaces.
func (p *Presentation) qualify(scope markup.Node, fragment string) string {
	if p.pkg.Strict() {
		fragment = drawing.StrictPercentages(fragment)
	}
	end := strings.IndexAny(fragment, " />")
	var decls strings.Builder
	for _, f := range fragmentPrefixes {
		if !strings.Contains(fragment, "<"+f.prefix+":") && !strings.Contains(fragment, " "+f.prefix+":") {
			continue
		}
		if uri, ok := scope.LookupNamespace(f.prefix); !ok || markup.Canonical(uri) != f.ns {
			decls.WriteString(" xmlns:" + f.prefix + `="` + p.namespace(f.ns) + `"`)
		}
	}
	return fragment[:end] + decls.String() + fragment[end:]
}

// appendTo adds an element as the last child of parent.
func (p *Presentation) appendTo(parent markup.Node, fragment string) (markup.Node, error) {
	return parent.AppendXML(p.qualify(parent, fragment))
}

// insertBefore adds an element before next, a child element.
func (p *Presentation) insertBefore(next markup.Node, fragment string) (markup.Node, error) {
	return next.InsertXMLBefore(p.qualify(next.Parent(), fragment))
}

// ensureChild returns the child of parent with the given name, adding it where
// the schema wants it when it is missing: order lists the local names of the
// children of parent in their sequence.
func (p *Presentation) ensureChild(parent markup.Node, ns, prefix, local string, order []string) (markup.Node, error) {
	if c := parent.Child(ns, local); !c.IsZero() {
		return c, nil
	}
	return p.insertOrdered(parent, local, "<"+prefix+":"+local+"/>", order)
}

// insertOrdered adds an element named local at its place in the sequence.
func (p *Presentation) insertOrdered(parent markup.Node, local, fragment string, order []string) (markup.Node, error) {
	at := slices.Index(order, local)
	for c := range parent.Elements() {
		if slices.Index(order, c.LocalName()) > at {
			return p.insertBefore(c, fragment)
		}
	}
	return p.appendTo(parent, fragment)
}

var presentationOrder = []string{
	"sldMasterIdLst", "notesMasterIdLst", "handoutMasterIdLst", "sldIdLst", "sldSz", "notesSz",
	"smartTags", "embeddedFontLst", "custShowLst", "photoAlbum", "custDataLst", "kinsoku",
	"defaultTextStyle", "modifyVerifier", "extLst",
}

// setRelID sets the r:id of an element, declaring the prefix if need be.
func (p *Presentation) setRelID(n markup.Node, id string) error {
	if uri, ok := n.LookupNamespace("r"); !ok || markup.Canonical(uri) != nsR {
		if err := n.SetAttr(markup.XMLNSNamespace, "r", p.namespace(nsR)); err != nil {
			return err
		}
	}
	return n.SetAttr(nsR, "id", id)
}
