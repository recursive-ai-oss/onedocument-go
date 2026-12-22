package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

type (
	name = markup.Name
	node = markup.Node
)

// def is one definition of a global component: a node of one schema file.
type def struct {
	node   markup.Node
	schema *xsd
}

type xsd struct {
	file              string // relative to the schema directory
	set               string // "transitional", "strict", "opc" or the document
	target            string
	qualifiedAttrs    bool
	qualifiedElements bool
}

func (x *xsd) strict() bool { return x.set == "strict" }

// library is every global component of every schema, by kind and name.
type library struct {
	schemas []*xsd
	defs    map[string]map[name][]def // kind, name
	order   map[string][]name         // names in the order first seen
	roots   map[*xsd]markup.Node
}

func is(n markup.Node, local string) bool { return n.Is(nsXSD, local) }

func attr(n markup.Node, local string) string {
	v, _ := n.Attr("", local)
	return v
}

// load reads the schemas below dir: the Transitional ones first, so that where
// the variants differ in order, theirs is kept.
func load(dir string) (*library, error) {
	l := &library{defs: map[string]map[name][]def{}, order: map[string][]name{}, roots: map[*xsd]markup.Node{}}
	for _, set := range []string{"transitional", "strict", "opc", "microsoft"} {
		var files []string
		err := filepath.WalkDir(filepath.Join(dir, set), func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".xsd") {
				files = append(files, p)
			}
			return err
		})
		if err != nil {
			return nil, err
		}
		if set == "microsoft" {
			slices.SortStableFunc(files, func(a, b string) int {
				order := func(p string) int { return slices.Index(extensionDocs, filepath.Base(filepath.Dir(p))) }
				return order(a) - order(b)
			})
		}
		for _, file := range files {
			if err := l.read(dir, set, file); err != nil {
				return nil, fmt.Errorf("%s: %w", file, err)
			}
		}
	}
	return l, nil
}

func (l *library) read(dir, set, file string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	doc, err := markup.Parse(data)
	if err != nil {
		return err
	}
	root := doc.Root()
	rel, err := filepath.Rel(dir, file)
	if err != nil {
		return err
	}
	x := &xsd{
		file: filepath.ToSlash(rel), set: set,
		target:            markup.Canonical(attr(root, "targetNamespace")),
		qualifiedAttrs:    attr(root, "attributeFormDefault") == "qualified",
		qualifiedElements: attr(root, "elementFormDefault") == "qualified",
	}
	if _, ok := namespaces[x.target]; !ok {
		return fmt.Errorf("the namespace %q has no package", x.target)
	}
	l.schemas = append(l.schemas, x)
	l.roots[x] = root
	for c := range root.Elements() {
		kind := c.LocalName()
		switch kind {
		case "complexType", "simpleType", "group", "attributeGroup", "element", "attribute":
		case "import", "annotation":
			continue
		default:
			return fmt.Errorf("unexpected %s at the top level", kind)
		}
		key := name{Space: x.target, Local: attr(c, "name")}
		if l.defs[kind] == nil {
			l.defs[kind] = map[name][]def{}
		}
		if l.defs[kind][key] == nil {
			l.order[kind] = append(l.order[kind], key)
		}
		l.defs[kind][key] = append(l.defs[kind][key], def{c, x})
	}
	return nil
}

// qname resolves a qualified name written in a schema.
func qname(n markup.Node, x *xsd, q string) name {
	prefix, local, ok := strings.Cut(q, ":")
	if !ok {
		prefix, local = "", q
	}
	uri, bound := n.LookupNamespace(prefix)
	if !bound && prefix == "" {
		uri = x.target
	}
	return name{Space: markup.Canonical(uri), Local: local}
}

// find returns the definition a reference from schema x means: the one of the
// same variant of the standard when there is one.
func (l *library) find(kind string, key name, x *xsd) (def, bool) {
	list := l.defs[kind][key]
	for _, d := range list {
		if d.schema.strict() == x.strict() {
			return d, true
		}
	}
	if len(list) == 0 {
		return def{}, false
	}
	return list[0], true
}
