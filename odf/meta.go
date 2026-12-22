package odf

import (
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// Metadata is what office:meta says of a document (Part 3, 4.3). The values are
// the file's own strings; "" is absent.
type Metadata struct {
	Title, Subject, Description string
	// InitialCreator wrote the document and Creator changed it last.
	InitialCreator, Creator string
	Created, Modified       string // dateTime values as written
	Language, Generator     string
	Keywords                []string
	UserDefined             []UserProperty
	// Statistics holds the attributes of meta:document-statistic by their
	// names, such as "page-count". SetMetadata does not write them.
	Statistics map[string]string
}

// UserProperty is one meta:user-defined element.
type UserProperty struct {
	Name, Value string
	// Type is meta:value-type: "" for text, else "float", "date", "time" or
	// "boolean".
	Type string
}

type metaField struct {
	space, prefix, local string
	value                func(*Metadata) *string
}

var metaFields = []metaField{
	{NSMeta, "meta", "generator", func(m *Metadata) *string { return &m.Generator }},
	{NSDC, "dc", "title", func(m *Metadata) *string { return &m.Title }},
	{NSDC, "dc", "description", func(m *Metadata) *string { return &m.Description }},
	{NSDC, "dc", "subject", func(m *Metadata) *string { return &m.Subject }},
	{NSMeta, "meta", "initial-creator", func(m *Metadata) *string { return &m.InitialCreator }},
	{NSDC, "dc", "creator", func(m *Metadata) *string { return &m.Creator }},
	{NSMeta, "meta", "creation-date", func(m *Metadata) *string { return &m.Created }},
	{NSDC, "dc", "date", func(m *Metadata) *string { return &m.Modified }},
	{NSDC, "dc", "language", func(m *Metadata) *string { return &m.Language }},
}

// Metadata returns the metadata of the document; a document without any has
// the zero value.
func (p *Package) Metadata() (Metadata, error) {
	var m Metadata
	if p.flat == nil && !p.Has(MetaPart) {
		return m, nil
	}
	doc, err := p.XML(MetaPart)
	if err != nil {
		return m, err
	}
	for n := range doc.Root().Child(NSOffice, "meta").Elements() {
		switch {
		case n.Is(NSMeta, "keyword"):
			m.Keywords = append(m.Keywords, n.Text())
		case n.Is(NSMeta, "user-defined"):
			u := UserProperty{Value: n.Text()}
			u.Name, _ = n.Attr(NSMeta, "name")
			u.Type, _ = n.Attr(NSMeta, "value-type")
			m.UserDefined = append(m.UserDefined, u)
		case n.Is(NSMeta, "document-statistic"):
			m.Statistics = map[string]string{}
			for a := range n.Attrs() {
				if a.Name.Space == NSMeta {
					m.Statistics[a.Name.Local] = a.Value
				}
			}
		default:
			for _, f := range metaFields {
				if n.Is(f.space, f.local) {
					*f.value(&m) = n.Text()
				}
			}
		}
	}
	return m, nil
}

// SetMetadata replaces the metadata, leaving the statistics and any element it
// does not know. A package without meta.xml gets one.
func (p *Package) SetMetadata(m Metadata) error {
	if p.flat == nil && !p.Has(MetaPart) {
		data := xmlHeader + "<office:document-meta" + Declarations() + ` office:version="1.3"><office:meta/></office:document-meta>`
		if err := p.Set(MetaPart, "text/xml", []byte(data)); err != nil {
			return err
		}
	}
	if p.Encrypted() {
		return errEncryptedWrite()
	}
	doc, err := p.XML(MetaPart)
	if err != nil {
		return err
	}
	root := doc.Root()
	meta := root.Child(NSOffice, "meta")
	if meta.IsZero() {
		// office:meta comes first in a flat document.
		if meta, err = root.PrependXML(`<office:meta xmlns:office="` + NSOffice + `"/>`); err != nil {
			return err
		}
	}
	var old []markup.Node
	for n := range meta.Elements() {
		known := n.Is(NSMeta, "keyword") || n.Is(NSMeta, "user-defined")
		for _, f := range metaFields {
			known = known || n.Is(f.space, f.local)
		}
		if known {
			old = append(old, n)
		}
	}
	for _, n := range old {
		if err := n.Remove(); err != nil {
			return err
		}
	}
	if xml := m.elements(); xml != "" {
		_, err = meta.AppendXML(xml)
	}
	return err
}

func (m Metadata) elements() string {
	var b strings.Builder
	add := func(prefix, space, local, attrs, value string) {
		b.WriteString("<" + prefix + ":" + local + " xmlns:" + prefix + `="` + space + `"` + attrs + ">" +
			markup.Escape(value) + "</" + prefix + ":" + local + ">")
	}
	for _, f := range metaFields {
		if v := *f.value(&m); v != "" {
			add(f.prefix, f.space, f.local, "", v)
		}
	}
	for _, k := range m.Keywords {
		add("meta", NSMeta, "keyword", "", k)
	}
	for _, u := range m.UserDefined {
		attrs := ` meta:name="` + markup.Escape(u.Name) + `"`
		if u.Type != "" {
			attrs += ` meta:value-type="` + markup.Escape(u.Type) + `"`
		}
		add("meta", NSMeta, "user-defined", attrs, u.Value)
	}
	return b.String()
}
