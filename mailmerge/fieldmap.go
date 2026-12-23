package mailmerge

import (
	"strings"
	"unicode"

	"recursiveai.org/go/onedocument/markup"
)

// WithFieldMap says which member of the data holds a part of an address or of a
// name, by the name Word gives the part, such as "First Name" or "Postal Code"
// (see the package documentation for the list). Spaces and the case of the
// part's name do not matter. It takes the place of what the document's mail
// merge settings say for that part, and MERGEFIELD with \m reads it too. An
// empty member means the data has no such part.
func WithFieldMap(members map[string]string) Option {
	return option(func(c *config) {
		c.fieldMap = make(map[string]string, len(members))
		for part, member := range members {
			c.fieldMap[partKey(part)] = member
		}
	})
}

// partKey is the form in which the names of parts are compared.
func partKey(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '_' {
			return -1
		}
		return unicode.ToLower(r)
	}, name)
}

// wordParts are the fields Word maps data to, in the order of the
// w:fieldMapData elements that stand for them ([MS-OI29500] 2.1.369).
var wordParts = []string{"Unique Identifier", "Courtesy Title", "First Name", "Middle Name", "Last Name", "Suffix",
	"Nickname", "Job Title", "Company", "Address 1", "Address 2", "City", "State", "Postal Code", "Country or Region",
	"Business Phone", "Business Fax", "Home Phone", "Home Fax", "E-mail Address", "Web Page",
	"Spouse/Partner Courtesy Title", "Spouse/Partner First Name", "Spouse/Partner Middle Name",
	"Spouse/Partner Last Name", "Spouse/Partner Nickname", "Phonetic Guide for First Name",
	"Phonetic Guide for Last Name", "Address 3", "Department"}

// readFieldMap reads the column mapping of the data source (ECMA-376 Part 1,
// 17.14.15). A map that names none of its parts maps them by their order, as
// Word does.
func (m *merger) readFieldMap(odso markup.Node) {
	var entries []markup.Node
	named := false
	for n := range odso.Elements() {
		if isW(n, "fieldMapData") {
			entries = append(entries, n)
			named = named || wAttr(n.Child(nsW, "mappedName"), "val") != ""
			if d := n.Child(nsW, "dynamicAddress"); !d.IsZero() {
				on := isOn(d)
				m.dynamic = &on
			}
		}
	}
	for i, n := range entries {
		if wAttr(n.Child(nsW, "type"), "val") == "null" {
			continue
		}
		to := wAttr(n.Child(nsW, "mappedName"), "val")
		if !named && len(entries) == len(wordParts) {
			to = wordParts[i]
		}
		if column := wAttr(n.Child(nsW, "name"), "val"); to != "" && column != "" {
			m.mapped[partKey(to)] = column
		}
	}
}

// isOn reads an element of the schema's on/off type.
func isOn(n markup.Node) bool {
	v := wAttr(n, "val")
	return v != "0" && v != "false" && v != "off"
}

// column returns the data member a part is mapped to.
func (m *merger) column(part string) (string, bool) {
	if member, ok := m.cfg.fieldMap[partKey(part)]; ok {
		return member, true
	}
	member, ok := m.mapped[partKey(part)]
	return member, ok
}
