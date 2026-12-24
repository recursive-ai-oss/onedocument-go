package markup

import "strings"

// Name is an element or attribute name: a namespace URI, "" for none, and the
// local name. Strict namespaces are reported as their Transitional form (see
// [Canonical]).
type Name struct{ Space, Local string }

// Namespace URIs that every consumer of markup needs.
const (
	XMLNamespace = "http://www.w3.org/XML/1998/namespace"
	// XMLNSNamespace is the namespace reported for namespace declarations.
	XMLNSNamespace = "http://www.w3.org/2000/xmlns/"
	// CompatibilityNamespace is Markup Compatibility (ECMA-376 Part 3).
	CompatibilityNamespace = "http://schemas.openxmlformats.org/markup-compatibility/2006"
)

const (
	strictRoot       = "http://purl.oclc.org/ooxml/"
	transitionalRoot = "http://schemas.openxmlformats.org/"
)

// Canonical maps a namespace URI or relationship type of Strict Office Open XML
// (ECMA-376 Part 1) to its Transitional equivalent, and returns every other
// string unchanged.
func Canonical(uri string) string {
	rest, ok := strings.CutPrefix(uri, strictRoot)
	if !ok {
		return uri
	}
	group, name, ok := strings.Cut(rest, "/")
	if !ok {
		return uri
	}
	switch group {
	case "wordprocessingml", "spreadsheetml", "presentationml", "drawingml", "schemaLibrary":
		return transitionalRoot + group + "/2006/" + name
	case "officeDocument":
		// Relationship types and namespaces whose names are hyphenated in the
		// Transitional form.
		name = strings.Replace(name, "extendedProperties", "extended-properties", 1)
		name = strings.Replace(name, "customProperties", "custom-properties", 1)
		return transitionalRoot + group + "/2006/" + name
	}
	return uri
}

// Escape returns s escaped for use in XML fragments, both as character data and
// inside a double-quoted attribute value. Characters XML cannot carry become
// U+FFFD.
func Escape(s string) string {
	// Most strings need nothing and are returned as they are.
	for i := 0; ; i++ {
		if i == len(s) {
			return s
		}
		if c := s[i]; c < 0x20 || c >= 0x80 || c == '&' || c == '<' || c == '>' || c == '"' {
			break
		}
	}
	return string(appendEscapedAll(nil, s))
}
