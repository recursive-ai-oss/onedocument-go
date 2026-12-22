package schema

import (
	"iter"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

func invalid(code, msg string) error {
	return diag.NewError(diag.ErrInvalid, code, diag.Location{}, msg)
}

var errNoNode = invalid("schema.no-element", "the element does not exist")

// Each iterates over the child elements of n with the given name. The child
// being visited may be removed during the iteration.
func Each(n markup.Node, space, local string) iter.Seq[markup.Node] {
	return func(yield func(markup.Node) bool) {
		for c := range n.Elements() {
			if c.Is(space, local) && !yield(c) {
				return
			}
		}
	}
}

// Ensure returns the first child of n that is t.Children[i], inserting an empty
// one where the schema puts it if there is none. n is an element of type t.
func Ensure(n markup.Node, t *Type, i int) (markup.Node, error) {
	if c := n.Child(t.Children[i].Space, t.Children[i].Local); !c.IsZero() {
		return c, nil
	}
	return Insert(n, t, i)
}

// Insert adds an empty child t.Children[i] to n, an element of type t: after
// the children the schema puts before it or beside it, and before those it puts
// later. Content the type does not name stays where it is. It fails with an
// error matching [diag.ErrInvalid] when n already holds another alternative of
// the same choice.
func Insert(n markup.Node, t *Type, i int) (markup.Node, error) {
	if n.Kind() != markup.ElementNode {
		return markup.Node{}, errNoNode
	}
	e := &t.Children[i]
	if e.Choice != 0 {
		for c := range n.Elements() {
			have := t.known(c)
			if have != nil && have.Choice == e.Choice && have.Alternative != e.Alternative {
				return markup.Node{}, invalid("schema.choice-taken",
					"the element cannot hold both "+have.Local+" and "+e.Local)
			}
		}
	}
	// Looked for from the end, so that appending row after row stays cheap.
	var before markup.Node
	last := n.LastChild()
	if !last.IsZero() && last.Kind() != markup.ElementNode {
		last = last.PrevElement()
	}
	for c := last; !c.IsZero(); c = c.PrevElement() {
		if have := t.known(c); have != nil {
			if have.Rank <= e.Rank {
				break
			}
			before = c
		}
	}
	prefix, declare := prefixFor(n, e.Space)
	name, decl := e.Local, ""
	if prefix != "" {
		name = prefix + ":" + e.Local
	}
	if declare {
		uri := e.Space
		if strict(n) {
			uri = strictURI(uri)
		}
		decl = " xmlns:" + prefix + `="` + markup.Escape(uri) + `"`
	}
	fragment := "<" + name + decl + "/>"
	if before.IsZero() {
		return n.AppendXML(fragment)
	}
	return before.InsertXMLBefore(fragment)
}

// known returns the description of the child c, looking into
// mc:AlternateContent for the element it stands for.
func (t *Type) known(c markup.Node) *Element {
	if c.Is(markup.CompatibilityNamespace, "AlternateContent") {
		for branch := range c.Elements() {
			for inner := range branch.Elements() {
				if e := t.Child(inner.NamespaceURI(), inner.LocalName()); e != nil {
					return e
				}
			}
		}
		return nil
	}
	return t.Child(c.NamespaceURI(), c.LocalName())
}

// The prefixes documents conventionally use, for namespaces that are not yet
// declared where an element or attribute is to be written.
var prefixes = map[string]string{
	"http://schemas.openxmlformats.org/wordprocessingml/2006/main":              "w",
	"http://schemas.openxmlformats.org/spreadsheetml/2006/main":                 "x",
	"http://schemas.openxmlformats.org/presentationml/2006/main":                "p",
	"http://schemas.openxmlformats.org/drawingml/2006/main":                     "a",
	"http://schemas.openxmlformats.org/drawingml/2006/chart":                    "c",
	"http://schemas.openxmlformats.org/drawingml/2006/diagram":                  "dgm",
	"http://schemas.openxmlformats.org/drawingml/2006/picture":                  "pic",
	"http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing":    "wp",
	"http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing":       "xdr",
	"http://schemas.openxmlformats.org/officeDocument/2006/math":                "m",
	"http://schemas.openxmlformats.org/officeDocument/2006/relationships":       "r",
	"http://schemas.openxmlformats.org/officeDocument/2006/docPropsVTypes":      "vt",
	"http://schemas.openxmlformats.org/officeDocument/2006/extended-properties": "ep",
	"http://schemas.openxmlformats.org/package/2006/metadata/core-properties":   "cp",
	"http://purl.org/dc/elements/1.1/":                                          "dc",
	"http://purl.org/dc/terms/":                                                 "dcterms",
	"urn:schemas-microsoft-com:vml":                                             "v",
	"urn:schemas-microsoft-com:office:office":                                   "o",
}

// prefixFor returns the prefix to write a name of the namespace with at n, and
// whether it has to be declared first.
func prefixFor(n markup.Node, space string) (prefix string, declare bool) {
	if space == "" {
		return "", false
	}
	if p, ok := n.LookupPrefix(space); ok {
		return p, false
	}
	base := prefixes[space]
	if base == "" {
		base = "ns"
	}
	prefix = base
	for i := 2; ; i++ {
		if _, taken := n.LookupNamespace(prefix); !taken {
			return prefix, true
		}
		prefix = base + strconv.Itoa(i)
	}
}

const strictRoot = "http://purl.oclc.org/ooxml/"

// strict reports whether n is part of a Strict document.
func strict(n markup.Node) bool {
	d := n.Document()
	return d != nil && strings.HasPrefix(d.Root().NamespaceURI(), strictRoot)
}

// strictURI returns the Strict form of a namespace of the standard, and any
// other namespace unchanged.
func strictURI(uri string) string {
	rest, ok := strings.CutPrefix(uri, "http://schemas.openxmlformats.org/")
	if !ok {
		return uri
	}
	group, name, ok := strings.Cut(rest, "/2006/")
	if !ok {
		return uri
	}
	switch group {
	case "officeDocument":
		name = strings.Replace(name, "extended-properties", "extendedProperties", 1)
		name = strings.Replace(name, "custom-properties", "customProperties", 1)
	case "wordprocessingml", "spreadsheetml", "presentationml", "drawingml", "schemaLibrary":
	default:
		return uri
	}
	return strictRoot + group + "/" + name
}

// SetAttr sets an attribute of n, declaring its namespace on n if no prefix for
// it is in scope. The namespace of an unqualified attribute is "".
func SetAttr(n markup.Node, space, local, value string) error {
	if n.Kind() != markup.ElementNode {
		return errNoNode
	}
	if space != "" && space != markup.XMLNamespace {
		if _, ok := n.Attr(space, local); !ok {
			// An attribute takes no default namespace, so it needs a prefix.
			if p, ok := n.LookupPrefix(space); !ok || p == "" {
				base := prefixes[space]
				if base == "" {
					base = "ns"
				}
				prefix := base
				for i := 2; ; i++ {
					if _, taken := n.LookupNamespace(prefix); !taken {
						break
					}
					prefix = base + strconv.Itoa(i)
				}
				uri := space
				if strict(n) {
					uri = strictURI(uri)
				}
				if err := n.SetAttr(markup.XMLNSNamespace, prefix, uri); err != nil {
					return err
				}
			}
		}
	}
	return n.SetAttr(space, local, value)
}

// SetText replaces the content of n with character data, setting
// xml:space="preserve" when the text begins or ends with white space.
func SetText(n markup.Node, s string) error {
	if err := n.SetText(s); err != nil {
		return err
	}
	if s != "" && s != strings.Trim(s, " \t\r\n") {
		return n.SetAttr(markup.XMLNamespace, "space", "preserve")
	}
	return nil
}
