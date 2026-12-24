// Package scrub holds what removing content from a package takes: editing
// parts, cutting elements together with their relationships, and writing a
// package that holds nothing but its parts.
package scrub

import (
	"bytes"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/internal/zipio"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Namespaces, in their Transitional form.
const (
	NSW   = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	NSS   = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	NSP   = "http://schemas.openxmlformats.org/presentationml/2006/main"
	NSA   = "http://schemas.openxmlformats.org/drawingml/2006/main"
	NSR   = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	NSMC  = markup.CompatibilityNamespace
	NSVML = "urn:schemas-microsoft-com:vml"
)

// Kind is the family of a package.
type Kind uint8

// The kinds. Other is a package whose main part is none of the three in XML.
const (
	Other Kind = iota
	Word
	Sheet
	Show
)

// Doc is a package being examined or edited.
type Doc struct {
	Pkg  *opc.Package
	Kind Kind
	Lim  diag.Limits
	Stop *stop.Check // nil where nothing ends the work
	xml  map[*opc.Part]*parsed
}

type parsed struct {
	doc  *markup.Document
	refs map[string]bool // the relationship ids named when the part was read
	err  error
	// named lists the elements that name each relationship id. It is made
	// when a relationship is first dropped, so that dropping many does not
	// read the part many times over.
	named map[string][]markup.Node
}

// Open reads an Office Open XML package.
func Open(data []byte, lim diag.Limits) (*Doc, error) {
	pkg, err := opc.OpenBytes(data, opc.WithLimits(lim))
	if err != nil {
		return nil, err
	}
	d := &Doc{Pkg: pkg, Lim: lim.WithDefaults(), xml: map[*opc.Part]*parsed{}}
	if m := pkg.MainPart(); m != nil && IsXML(m) {
		ct := strings.ToLower(m.ContentType())
		switch {
		case strings.Contains(ct, "wordprocessingml") || strings.Contains(ct, "ms-word"):
			d.Kind = Word
		case strings.Contains(ct, "spreadsheetml") || strings.Contains(ct, "ms-excel"):
			d.Kind = Sheet
		case strings.Contains(ct, "presentationml") || strings.Contains(ct, "ms-powerpoint"):
			d.Kind = Show
		}
	}
	return d, nil
}

// IsXML reports whether the content type or the name of a part says it is XML.
func IsXML(q *opc.Part) bool {
	ct := strings.ToLower(q.ContentType())
	if strings.HasSuffix(ct, "+xml") || strings.HasSuffix(ct, "/xml") || strings.HasSuffix(ct, "vmldrawing") {
		return true
	}
	switch strings.ToLower(path.Ext(q.Name())) {
	case ".xml", ".vml", ".rels":
		return true
	}
	return false
}

func (d *Doc) parse(q *opc.Part) *parsed {
	if p := d.xml[q]; p != nil {
		return p
	}
	if err := d.Stop.Err(); err != nil {
		return &parsed{err: err}
	}
	p := &parsed{}
	var data []byte
	if data, p.err = q.Data(); p.err == nil {
		p.doc, p.err = markup.Parse(data, markup.WithLimits(d.Lim), markup.WithPart(q.Name()))
	}
	if p.err == nil {
		p.refs = referenced(p.doc)
	}
	d.xml[q] = p
	return p
}

// Root returns the root element of a part, or the zero Node when the part is
// nil, is not XML or cannot be read.
func (d *Doc) Root(q *opc.Part) markup.Node {
	if q == nil || !IsXML(q) {
		return markup.Node{}
	}
	if p := d.parse(q); p.err == nil {
		return p.doc.Root()
	}
	return markup.Node{}
}

// Err reports why an XML part could not be read, or nil.
func (d *Doc) Err(q *opc.Part) error {
	if !IsXML(q) {
		return nil
	}
	return d.parse(q).err
}

// Parts returns the parts in stored order.
func (d *Doc) Parts() []*opc.Part { return slices.Collect(d.Pkg.Parts()) }

// Attached reports whether n is still in its document.
func Attached(n markup.Node) bool {
	for ; !n.IsZero(); n = n.Parent() {
		if n.Kind() == markup.DocumentNode {
			return true
		}
	}
	return false
}

// Elements returns n and every element below it, in document order. The list
// stays valid while elements are removed.
func Elements(n markup.Node) []markup.Node {
	if n.IsZero() {
		return nil
	}
	out := []markup.Node{n}
	for c := range n.Descendants() {
		if c.Kind() == markup.ElementNode {
			out = append(out, c)
		}
	}
	return out
}

// Find returns the elements at or below n with the given name.
func Find(n markup.Node, space, local string) []markup.Node {
	// Without listing every element first: a part is searched many times.
	var out []markup.Node
	if n.IsZero() {
		return out
	}
	if n.Is(space, local) {
		out = append(out, n)
	}
	for e := range n.Descendants() {
		if e.Kind() == markup.ElementNode && e.Is(space, local) {
			out = append(out, e)
		}
	}
	return out
}

// Ancestor returns the nearest of n and its ancestors that is accepted.
func Ancestor(n markup.Node, accept func(markup.Node) bool) markup.Node {
	for ; !n.IsZero() && n.Kind() == markup.ElementNode; n = n.Parent() {
		if accept(n) {
			return n
		}
	}
	return markup.Node{}
}

// Val returns the value of an attribute of n that has no namespace or the
// namespace of n.
func Val(n markup.Node, local string) string {
	if v, ok := n.Attr("", local); ok {
		return v
	}
	v, _ := n.Attr(n.NamespaceURI(), local)
	return v
}

func referenced(doc *markup.Document) map[string]bool {
	refs := map[string]bool{}
	for _, e := range Elements(doc.Root()) {
		for a := range e.Attrs() {
			if a.Name.Space == NSR {
				refs[a.Value] = true
			}
		}
	}
	return refs
}

// wrappers are elements that must not stay once nothing is in them.
var wrappers = map[string]bool{
	"ext": true, "extLst": true, "custDataLst": true, "tableParts": true, "controls": true, "oleObjects": true,
	"externalReferences": true, "drawing": true, "pict": true, "object": true, "definedNames": true,
	"hyperlinks": true, "pivotCaches": true, "custShowLst": true, "dataValidations": true,
}

// Cut removes an element. Markup-compatibility alternatives holding it go
// with it, since each repeats the same object, and so do wrappers, and runs,
// that it leaves empty.
func Cut(n markup.Node) {
	if !Attached(n) {
		return
	}
	if ac := Ancestor(n.Parent(), func(e markup.Node) bool { return e.Is(NSMC, "AlternateContent") }); !ac.IsZero() {
		n = ac
	}
	for {
		parent := n.Parent()
		if n.Remove() != nil {
			return
		}
		switch {
		case parent.Kind() != markup.ElementNode:
			return
		case wrappers[parent.LocalName()] && parent.FirstElement().IsZero():
		case parent.LocalName() == "r" && emptyRun(parent):
		default:
			// Counting down, not counting again: a list may be long.
			if v, ok := parent.Attr("", "count"); ok {
				if c, err := strconv.Atoi(v); err == nil && c > 0 {
					_ = parent.SetAttr("", "count", strconv.Itoa(c-1))
				}
			}
			return
		}
		n = parent
	}
}

func emptyRun(r markup.Node) bool {
	if r.NamespaceURI() != NSW {
		return false
	}
	for c := range r.Elements() {
		if c.LocalName() != "rPr" {
			return false
		}
	}
	return true
}

// DropRel removes a relationship of a part, or of the package when q is nil,
// and every element of the part that names it.
func (d *Doc) DropRel(q *opc.Part, id string) {
	rels := d.Rels(q)
	if rels == nil {
		return
	}
	if q != nil {
		for _, e := range d.naming(q, id) {
			if !Attached(e) {
				continue
			}
			for a := range e.Attrs() {
				if a.Name.Space != NSR || a.Value != id {
					continue
				}
				switch e.LocalName() {
				case "pageSetup":
					e.RemoveAttr(NSR, a.Name.Local)
				default:
					Cut(e)
				}
				break
			}
		}
	}
	rels.Remove(id)
}

// naming returns the elements of q that name the relationship id.
func (d *Doc) naming(q *opc.Part, id string) []markup.Node {
	root := d.Root(q)
	if root.IsZero() {
		return nil
	}
	p := d.xml[q]
	if p.named == nil {
		p.named = map[string][]markup.Node{}
		for _, e := range Elements(root) {
			for a := range e.Attrs() {
				if a.Name.Space == NSR {
					p.named[a.Value] = append(p.named[a.Value], e)
				}
			}
		}
	}
	return p.named[id]
}

// Rels returns the relationships of a part, or of the package when q is nil;
// nil when they cannot be read.
func (d *Doc) Rels(q *opc.Part) *opc.Relationships {
	if q == nil {
		return d.Pkg.Relationships()
	}
	r, err := q.Relationships()
	if err != nil {
		return nil
	}
	return r
}

// RelType returns the last segment of a relationship type.
func RelType(t string) string { return t[strings.LastIndexByte(t, '/')+1:] }

// Target returns the part an internal relationship of q points to, or nil.
func (d *Doc) Target(q *opc.Part, id string) *opc.Part {
	rels := d.Rels(q)
	if rels == nil {
		return nil
	}
	rel, ok := rels.ByID(id)
	if !ok || rel.External {
		return nil
	}
	return rels.Part(rel)
}

// Related returns the parts that q, or the package when q is nil, relates to
// with a relationship type of the given last segment.
func (d *Doc) Related(q *opc.Part, kind string) []*opc.Part {
	var out []*opc.Part
	rels := d.Rels(q)
	if rels == nil {
		return nil
	}
	for r := range rels.All() {
		if RelType(r.Type) == kind && !r.External {
			if p := rels.Part(r); p != nil {
				out = append(out, p)
			}
		}
	}
	return out
}

// Save writes the package: edited parts, without the relationships nothing
// names any more, the parts nothing reaches, or anything the archive held
// besides its parts.
func (d *Doc) Save() ([]byte, error) {
	for _, q := range d.Parts() {
		p := d.xml[q]
		if p == nil || p.err != nil || !p.doc.Modified() {
			continue
		}
		now := referenced(p.doc)
		for id := range p.refs {
			if rels := d.Rels(q); rels != nil && !now[id] {
				rels.Remove(id)
			}
		}
		q.SetData(p.doc.Bytes())
	}
	// A signature over content that has changed no longer holds.
	if d.Pkg.Modified() {
		for _, rel := range slices.Collect(d.Pkg.Relationships().All()) {
			if strings.HasSuffix(rel.Type, "/digital-signature/origin") {
				d.DropRel(nil, rel.ID)
			}
		}
	}
	if _, err := d.Pkg.Prune(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if _, err := d.Pkg.WriteZipTo(&b); err != nil {
		return nil, err
	}
	keep := map[string]bool{"[content_types].xml": true, "_rels/.rels": true}
	for q := range d.Pkg.Parts() {
		name := strings.ToLower(strings.TrimPrefix(q.Name(), "/"))
		keep[name] = true
		dir, file := path.Split(name)
		keep[dir+"_rels/"+file+".rels"] = true
	}
	var out bytes.Buffer
	err := zipio.Clean(&out, bytes.NewReader(b.Bytes()), int64(b.Len()), d.Lim, func(name string) bool {
		return keep[strings.ToLower(unescape(name))]
	})
	if err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// unescape undoes the percent-encoding of a zip item name (ECMA-376 Part 2,
// 7.3.4), so that it compares equal to its part name.
func unescape(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	if u, err := url.PathUnescape(s); err == nil {
		return u
	}
	return s
}
