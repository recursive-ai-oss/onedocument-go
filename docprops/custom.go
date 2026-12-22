package docprops

import (
	"iter"
	"math"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/markup"
)

// formatID is the property set of custom properties ([MS-OSHARED] 2.3.3).
const formatID = "{D5CDD505-2E9C-101B-9397-08002B2CF9AE}"

// customProperties iterates over the property elements.
func (p *Properties) customProperties() iter.Seq[markup.Node] {
	return func(yield func(markup.Node) bool) {
		doc := p.parts[customKind].doc
		if doc == nil {
			return
		}
		for n := range doc.Root().Elements() {
			if n.Is(customNS, "property") && !yield(n) {
				return
			}
		}
	}
}

// custom finds a property by name; names compare without regard to case.
func (p *Properties) custom(name string) markup.Node {
	for n := range p.customProperties() {
		if v, _ := n.Attr("", "name"); strings.EqualFold(v, name) {
			return n
		}
	}
	return markup.Node{}
}

// CustomNames iterates over the names of the custom properties in the order
// they are stored.
func (p *Properties) CustomNames() iter.Seq[string] {
	return func(yield func(string) bool) {
		for n := range p.customProperties() {
			if v, ok := n.Attr("", "name"); ok && !yield(v) {
				return
			}
		}
	}
}

// Custom returns a custom property. The value is a string, a bool, an int64, a
// float64 or a [time.Time], by the type it is stored with; a value of another
// type, or one that does not parse, is returned as its text.
func (p *Properties) Custom(name string) (any, bool) {
	n := p.custom(name)
	if n.IsZero() {
		return nil, false
	}
	v := n.FirstElement()
	text := v.Text()
	trimmed := strings.TrimSpace(text)
	switch v.LocalName() {
	case "bool":
		if b, err := strconv.ParseBool(trimmed); err == nil {
			return b, true
		}
	case "i1", "i2", "i4", "i8", "int", "ui1", "ui2", "ui4", "ui8", "uint":
		if i, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			return i, true
		}
	case "r4", "r8", "decimal":
		if f, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return f, true
		}
	case "filetime", "date":
		if t, ok := parseTime(trimmed); ok {
			return t, true
		}
	}
	return text, true
}

// CustomType returns the variant type a custom property is stored with, as the
// local name of its element (ECMA-376 Part 1, 22.4): "lpwstr", "i4", "i8",
// "r8", "bool", "filetime", "cy" and so on.
func (p *Properties) CustomType(name string) (string, bool) {
	n := p.custom(name)
	if n.IsZero() {
		return "", false
	}
	return n.FirstElement().LocalName(), true
}

func variant(value any) (kind, text string, err error) {
	integer := func(i int64) (string, string, error) {
		if i >= math.MinInt32 && i <= math.MaxInt32 {
			return "i4", strconv.FormatInt(i, 10), nil
		}
		return "i8", strconv.FormatInt(i, 10), nil
	}
	switch v := value.(type) {
	case string:
		return "lpwstr", v, nil
	case bool:
		return "bool", strconv.FormatBool(v), nil
	case int:
		return integer(int64(v))
	case int32:
		return "i4", strconv.FormatInt(int64(v), 10), nil
	case int64:
		return "i8", strconv.FormatInt(v, 10), nil
	case float64:
		s := strconv.FormatFloat(v, 'g', -1, 64)
		switch {
		case math.IsInf(v, 1):
			s = "INF"
		case math.IsInf(v, -1):
			s = "-INF"
		}
		return "r8", s, nil
	case time.Time:
		return "filetime", formatTime(v), nil
	}
	return "", "", invalid("a custom property is a string, bool, int, int32, int64, float64 or time.Time")
}

// SetCustom writes a custom property. A string is stored as vt:lpwstr, a bool
// as vt:bool, an int32 as vt:i4, an int64 as vt:i8, an int as whichever of the
// two it fits, a float64 as vt:r8 and a time as
// vt:filetime in UTC to the second. A property that exists keeps its name and
// id; a new one takes the id after the highest.
func (p *Properties) SetCustom(name string, value any) error {
	if name == "" {
		return invalid("a custom property needs a name")
	}
	kind, text, err := variant(value)
	if err != nil {
		return err
	}
	old := p.custom(name)
	if !old.IsZero() {
		if v := old.FirstElement(); v.LocalName() == kind && v.Text() == text {
			return nil
		}
	}
	root, err := p.root(customKind)
	if err != nil {
		return err
	}
	types := vtNS
	if strings.HasPrefix(root.NamespaceURI(), strictRoot) {
		types = strictRoot + "docPropsVTypes"
	}
	prefix, decl := bind(root, "vt", types)
	element := "<" + prefix + ":" + kind + decl + ">" + markup.Escape(text) + "</" + prefix + ":" + kind + ">"
	p.changed(customKind)
	if !old.IsZero() {
		if v := old.FirstElement(); !v.IsZero() {
			_, err = v.ReplaceXML(element)
		} else {
			_, err = old.AppendXML(element)
		}
		return err
	}
	pid := int64(1)
	for n := range p.customProperties() {
		v, _ := n.Attr("", "pid")
		if i, err := strconv.ParseInt(v, 10, 32); err == nil {
			pid = max(pid, i)
		}
	}
	tag := qualified(root.Prefix(), "property")
	_, err = root.AppendXML("<" + tag + ` fmtid="` + formatID + `" pid="` + strconv.FormatInt(pid+1, 10) +
		`" name="` + markup.Escape(name) + `">` + element + "</" + tag + ">")
	return err
}

// RemoveCustom removes a custom property and reports whether it was there.
func (p *Properties) RemoveCustom(name string) bool {
	n := p.custom(name)
	if n.IsZero() {
		return false
	}
	p.changed(customKind)
	return n.Remove() == nil
}
