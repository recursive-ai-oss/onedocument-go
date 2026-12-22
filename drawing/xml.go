package drawing

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// The namespaces of DrawingML in their Transitional form; markup reads the
// Strict forms as these.
const (
	Namespace              = "http://schemas.openxmlformats.org/drawingml/2006/main"
	RelationshipsNamespace = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"

	strictNamespace     = "http://purl.oclc.org/ooxml/drawingml/main"
	strictRelationships = "http://purl.oclc.org/ooxml/officeDocument/relationships"
)

var errNoNode = diag.NewError(diag.ErrInvalid, "drawing.no-element", diag.Location{}, "the element to edit does not exist")

// Reading helpers. An attribute that is missing or cannot be read is unset.

func str(n markup.Node, name string) Opt[string] {
	v, ok := n.Attr("", name)
	return Opt[string]{v, ok}
}

func attr(n markup.Node, name string) string {
	v, _ := n.Attr("", name)
	return v
}

func relAttr(n markup.Node, name string) string {
	v, _ := n.Attr(RelationshipsNamespace, name)
	return v
}

func optAttr[T any](n markup.Node, name string, parse func(string) (T, bool)) Opt[T] {
	s, ok := n.Attr("", name)
	if !ok {
		return Opt[T]{}
	}
	v, ok := parse(s)
	return Opt[T]{v, ok}
}

func boolAttr(n markup.Node, name string) Opt[bool]      { return optAttr(n, name, parseBool) }
func emuAttr(n markup.Node, name string) Opt[EMU]        { return optAttr(n, name, parseEMU) }
func pctAttr(n markup.Node, name string) Opt[Percentage] { return optAttr(n, name, parsePercent) }
func angleAttr(n markup.Node, name string) Opt[Angle]    { return optAttr(n, name, parseInt32[Angle]) }
func pointsAttr(n markup.Node, name string) Opt[TextPoints] {
	return optAttr(n, name, parseInt32[TextPoints])
}
func intAttr(n markup.Node, name string) Opt[int] { return optAttr(n, name, parseInt32[int]) }

func parseInt32[T ~int | ~int32](s string) (T, bool) {
	v, ok := parseInt(s)
	return T(max(-1<<31, min(1<<31-1, v))), ok
}

// dml returns the child of n in the DrawingML namespace.
func dml(n markup.Node, local string) markup.Node { return n.Child(Namespace, local) }

// consumer picks the branch of mc:AlternateContent that is read: with no
// extension namespaces understood, the fallback.
var consumer markup.Consumer

// dmlName returns the local name of a DrawingML element, or "".
func dmlName(n markup.Node) string {
	if local := n.LocalName(); n.Is(Namespace, local) {
		return local
	}
	return ""
}

// xw writes DrawingML fragments with the prefix "a".
type xw struct {
	strings.Builder
	open []string
}

// start opens an element. attrs are name and value pairs; a pair with an empty
// value is left out.
func (w *xw) start(name string, attrs ...string) {
	w.seal()
	w.WriteByte('<')
	if !strings.Contains(name, ":") {
		name = "a:" + name
	}
	w.WriteString(name)
	for i := 0; i+1 < len(attrs); i += 2 {
		if attrs[i+1] != "" {
			w.attr(attrs[i], attrs[i+1])
		}
	}
	w.open = append(w.open, name)
	w.open = append(w.open, "") // the start tag is not closed yet
}

func (w *xw) attr(name, value string) {
	w.WriteByte(' ')
	w.WriteString(name)
	w.WriteString(`="`)
	w.WriteString(markup.Escape(value))
	w.WriteByte('"')
}

func (w *xw) seal() {
	if n := len(w.open); n > 0 && w.open[n-1] == "" {
		w.open = w.open[:n-1]
		w.WriteByte('>')
	}
}

func (w *xw) end() {
	n := len(w.open)
	if w.open[n-1] == "" {
		w.WriteString("/>")
		w.open = w.open[:n-2]
		return
	}
	w.WriteString("</")
	w.WriteString(w.open[n-1])
	w.WriteByte('>')
	w.open = w.open[:n-1]
}

// leaf writes an element without content.
func (w *xw) leaf(name string, attrs ...string) {
	w.start(name, attrs...)
	w.end()
}

func itoa[T ~int | ~int32 | ~int64](v T) string { return strconv.FormatInt(int64(v), 10) }

func optItoa[T ~int | ~int32 | ~int64](o Opt[T]) string {
	if !o.Set {
		return ""
	}
	return itoa(o.Value)
}

func optBool(o Opt[bool]) string {
	switch {
	case !o.Set:
		return ""
	case o.Value:
		return "1"
	}
	return "0"
}

// declared adds to a fragment the namespace declarations it needs where it is
// to be placed: inside parent.
func declared(parent markup.Node, frag string) string {
	if frag == "" {
		return ""
	}
	strict := inStrict(parent)
	if strict {
		frag = StrictPercentages(frag)
	}
	var decls string
	for _, ns := range [...]struct{ prefix, space, strict string }{
		{"a", Namespace, strictNamespace}, {"r", RelationshipsNamespace, strictRelationships},
	} {
		if !strings.Contains(frag, "<"+ns.prefix+":") && !strings.Contains(frag, " "+ns.prefix+":") {
			continue
		}
		if uri, ok := parent.LookupNamespace(ns.prefix); ok && markup.Canonical(uri) == ns.space {
			continue
		}
		uri := ns.space
		if strict {
			uri = ns.strict
		}
		decls += " xmlns:" + ns.prefix + `="` + uri + `"`
	}
	if decls == "" {
		return frag
	}
	i := strings.IndexAny(frag, " />")
	return frag[:i] + decls + frag[i:]
}

// slot describes the content of an element as a sequence of places, each
// holding one of the space-separated DrawingML names.
type slots []string

func (s slots) of(n markup.Node) int {
	name := dmlName(n)
	if name == "" {
		if n.LocalName() == "extLst" {
			return len(s)
		}
		return -1
	}
	if name == "extLst" {
		return len(s)
	}
	return slices.IndexFunc(s, func(names string) bool { return slices.Contains(strings.Fields(names), name) })
}

// replace puts frag in place i of parent, removing what is there now. An empty
// frag only removes. Elements that are not part of the sequence stay.
func (s slots) replace(parent markup.Node, i int, frag string) error {
	if parent.IsZero() {
		return errNoNode
	}
	var old []markup.Node
	var after, before markup.Node
	for c := range parent.Elements() {
		switch at := s.of(c); {
		case at == i:
			old = append(old, c)
		case at >= 0 && at < i:
			after = c
		case at > i && before.IsZero():
			before = c
		}
	}
	if frag != "" {
		var err error
		switch {
		case len(old) > 0:
			_, err = old[0].ReplaceXML(declared(parent, frag))
			old = old[1:]
		case !after.IsZero():
			_, err = after.InsertXMLAfter(declared(parent, frag))
		case !before.IsZero():
			_, err = before.InsertXMLBefore(declared(parent, frag))
		default:
			_, err = parent.AppendXML(declared(parent, frag))
		}
		if err != nil {
			return err
		}
	}
	for _, n := range old {
		if err := n.Remove(); err != nil {
			return err
		}
	}
	return nil
}

// ensure returns the element of place i, creating it as <a:name/> when the
// place is empty.
func (s slots) ensure(parent markup.Node, i int, name string) (markup.Node, error) {
	find := func() markup.Node {
		for c := range parent.Elements() {
			if s.of(c) == i {
				return c
			}
		}
		return markup.Node{}
	}
	if n := find(); !n.IsZero() {
		return n, nil
	}
	if err := s.replace(parent, i, "<a:"+name+"/>"); err != nil {
		return markup.Node{}, err
	}
	return find(), nil
}

// setAttr writes an attribute, or removes it for an empty value.
func setAttr(n markup.Node, name, value string) error {
	if value == "" {
		n.RemoveAttr("", name)
		return nil
	}
	if inStrict(n) {
		value = strictValue(n.LocalName(), name, value)
	}
	return n.SetAttr("", name, value)
}

// setChanged writes the pairs of now whose value differs from that in was, so
// that a property that was not changed keeps the way it is spelled. Both list
// the same names in the same order.
func setChanged(n markup.Node, was, now []string) error {
	for i := 0; i+1 < len(now); i += 2 {
		if was[i+1] != now[i+1] {
			if err := setAttr(n, now[i], now[i+1]); err != nil {
				return err
			}
		}
	}
	return nil
}

// setAttrs writes name and value pairs as [setAttr] does.
func setAttrs(n markup.Node, pairs ...string) error {
	for i := 0; i+1 < len(pairs); i += 2 {
		if err := setAttr(n, pairs[i], pairs[i+1]); err != nil {
			return err
		}
	}
	return nil
}
