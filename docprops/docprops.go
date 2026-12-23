// Package docprops reads and edits the properties of a document: the core
// properties of the Open Packaging Conventions, the extended properties of
// the application and the custom properties of the user.
//
// Reading the title:
//
//	pkg, err := opc.OpenFile("report.docx")
//	if err != nil {
//		return err
//	}
//	defer pkg.Close()
//	props, err := docprops.FromPackage(pkg)
//	if err != nil {
//		return err
//	}
//	title, ok := props.Get(docprops.Title)
//	fmt.Println(title, ok)
//
// The parts are found through the package's relationships. A part is created
// when a property is first written to it, and a part that is not edited is
// left byte for byte as it was. Nothing is dated or signed by itself: the
// clock is never read.
package docprops

import (
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/xmltok"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

const (
	coreNS    = "http://schemas.openxmlformats.org/package/2006/metadata/core-properties"
	dcNS      = "http://purl.org/dc/elements/1.1/"
	dctermsNS = "http://purl.org/dc/terms/"
	xsiNS     = "http://www.w3.org/2001/XMLSchema-instance"
	extNS     = "http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"
	customNS  = "http://schemas.openxmlformats.org/officeDocument/2006/custom-properties"
	vtNS      = "http://schemas.openxmlformats.org/officeDocument/2006/docPropsVTypes"

	strictRoot = "http://purl.oclc.org/ooxml/officeDocument/"
)

type kind int

const (
	coreKind kind = iota
	appKind
	customKind
)

var kinds = [...]struct {
	rel, contentType, name, namespace, strict string
}{
	{"http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties",
		"application/vnd.openxmlformats-package.core-properties+xml", "core", coreNS, coreNS},
	{"http://schemas.openxmlformats.org/officeDocument/2006/relationships/extended-properties",
		"application/vnd.openxmlformats-officedocument.extended-properties+xml", "app", extNS, strictRoot + "extendedProperties"},
	{"http://schemas.openxmlformats.org/officeDocument/2006/relationships/custom-properties",
		"application/vnd.openxmlformats-officedocument.custom-properties+xml", "custom", customNS, strictRoot + "customProperties"},
}

// Field is a property with a fixed name.
type Field uint8

// The core properties (ECMA-376 Part 2, 8) and then the extended properties
// (ECMA-376 Part 1, 22.2) that hold one value.
const (
	Title Field = iota + 1
	Subject
	Creator
	Keywords
	Description
	LastModifiedBy
	Revision
	Category
	ContentStatus
	ContentType
	Identifier
	Language
	Version
	Created     // a date; see [Properties.Time]
	Modified    // a date
	LastPrinted // a date
	Application
	AppVersion
	Company
	Manager
	Template
	HyperlinkBase
	PresentationFormat
	DocSecurity
	TotalTime // minutes of editing
	Pages
	Words
	Characters
	CharactersWithSpaces
	Lines
	Paragraphs
	Slides
	Notes
	HiddenSlides
)

type field struct {
	kind          kind
	space, prefix string
	name          string
}

var fields = [...]field{
	Title: {coreKind, dcNS, "dc", "title"}, Subject: {coreKind, dcNS, "dc", "subject"},
	Creator: {coreKind, dcNS, "dc", "creator"}, Keywords: {coreKind, coreNS, "cp", "keywords"},
	Description: {coreKind, dcNS, "dc", "description"}, LastModifiedBy: {coreKind, coreNS, "cp", "lastModifiedBy"},
	Revision: {coreKind, coreNS, "cp", "revision"}, Category: {coreKind, coreNS, "cp", "category"},
	ContentStatus: {coreKind, coreNS, "cp", "contentStatus"}, ContentType: {coreKind, coreNS, "cp", "contentType"},
	Identifier: {coreKind, dcNS, "dc", "identifier"}, Language: {coreKind, dcNS, "dc", "language"},
	Version: {coreKind, coreNS, "cp", "version"}, Created: {coreKind, dctermsNS, "dcterms", "created"},
	Modified: {coreKind, dctermsNS, "dcterms", "modified"}, LastPrinted: {coreKind, coreNS, "cp", "lastPrinted"},
	Application: {appKind, extNS, "", "Application"}, AppVersion: {appKind, extNS, "", "AppVersion"},
	Company: {appKind, extNS, "", "Company"}, Manager: {appKind, extNS, "", "Manager"},
	Template: {appKind, extNS, "", "Template"}, HyperlinkBase: {appKind, extNS, "", "HyperlinkBase"},
	PresentationFormat: {appKind, extNS, "", "PresentationFormat"}, DocSecurity: {appKind, extNS, "", "DocSecurity"},
	TotalTime: {appKind, extNS, "", "TotalTime"}, Pages: {appKind, extNS, "", "Pages"},
	Words: {appKind, extNS, "", "Words"}, Characters: {appKind, extNS, "", "Characters"},
	CharactersWithSpaces: {appKind, extNS, "", "CharactersWithSpaces"}, Lines: {appKind, extNS, "", "Lines"},
	Paragraphs: {appKind, extNS, "", "Paragraphs"}, Slides: {appKind, extNS, "", "Slides"},
	Notes: {appKind, extNS, "", "Notes"}, HiddenSlides: {appKind, extNS, "", "HiddenSlides"},
}

// String returns the element name of the field.
func (f Field) String() string {
	if int(f) < len(fields) && f != 0 {
		return fields[f].name
	}
	return "field(" + strconv.Itoa(int(f)) + ")"
}

type part struct {
	part  *opc.Part
	doc   *markup.Document
	err   error // why an existing part cannot be used
	dirty bool
}

// Properties is the properties of one package. It may be read by several
// goroutines at once, but not while one of them edits it. Only one Properties
// of a package should be edited at a time.
type Properties struct {
	pkg     *opc.Package
	parts   [3]part
	defects []diag.Defect
}

type config struct{ lim diag.Limits }

// Option configures [FromPackage].
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits for reading the property parts.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// FromPackage reads the properties of a package. A package without any has empty
// ones. A property part that is damaged reads as empty, is reported by
// [Properties.Defects] and refuses edits; a part that exceeds a limit is an
// error.
func FromPackage(pkg *opc.Package, opts ...Option) (*Properties, error) {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	p := &Properties{pkg: pkg}
	for k, info := range kinds {
		rel, ok := pkg.Relationships().First(info.rel)
		if !ok {
			continue
		}
		q := pkg.Relationships().Part(rel)
		if q == nil {
			continue
		}
		data, err := q.Data()
		if err != nil {
			return nil, err
		}
		doc, err := markup.Parse(data, markup.WithPart(q.Name()), markup.WithLimits(c.lim))
		if err == nil && doc.Root().NamespaceURI() != info.namespace && doc.Root().Name().Space != info.namespace {
			err = diag.NewError(diag.ErrFormat, "docprops.unexpected-root", diag.Location{Part: q.Name()},
				"the root element is not that of the properties")
		}
		if err != nil {
			if _, limit := err.(*diag.LimitError); limit {
				return nil, err
			}
			p.parts[k] = part{part: q, err: err}
			p.defects = append(p.defects, diag.Defect{Code: "docprops.damaged-part", Severity: diag.Dropped,
				Message: err.Error(), Location: diag.Location{Part: q.Name()}})
			continue
		}
		p.parts[k] = part{part: q, doc: doc}
	}
	return p, nil
}

// Defects returns what was wrong with the property parts.
func (p *Properties) Defects() []diag.Defect { return append([]diag.Defect(nil), p.defects...) }

func (p *Properties) element(f Field) markup.Node {
	if f == 0 || int(f) >= len(fields) {
		return markup.Node{}
	}
	info := fields[f]
	doc := p.parts[info.kind].doc
	if doc == nil {
		return markup.Node{}
	}
	return doc.Root().Child(info.space, info.name)
}

// Get returns a property as written, and whether it is there.
func (p *Properties) Get(f Field) (string, bool) {
	n := p.element(f)
	return n.Text(), !n.IsZero()
}

func invalid(msg string) error {
	return diag.NewError(diag.ErrInvalid, "docprops.invalid-value", diag.Location{}, msg)
}

// Set writes a property; an empty value removes it. A date field takes only
// what [Properties.Time] can read.
func (p *Properties) Set(f Field, value string) error {
	if f == 0 || int(f) >= len(fields) {
		return invalid("no such property")
	}
	if _, ok := parseTime(value); value != "" && (f == Created || f == Modified || f == LastPrinted) && !ok {
		return invalid("not a date: " + value)
	}
	return p.set(fields[f], p.element(f), value, f == Created || f == Modified)
}

// Element returns the text of an element of the extended properties (ECMA-376
// Part 1, 22.2) by its name, such as "PresentationFormat", and whether it is
// there.
func (p *Properties) Element(name string) (string, bool) {
	n := p.extended(name)
	return n.Text(), !n.IsZero()
}

// SetElement writes an element of the extended properties by its name; an empty
// value removes it. The name is not checked against the schema. An element that
// holds other elements, such as "HeadingPairs", cannot be written this way.
func (p *Properties) SetElement(name, value string) error {
	if !xmltok.ValidName(name, false) {
		return invalid("not an element name: " + name)
	}
	old := p.extended(name)
	if !old.FirstElement().IsZero() {
		return invalid(name + " holds other elements")
	}
	return p.set(field{kind: appKind, space: extNS, name: name}, old, value, false)
}

func (p *Properties) extended(name string) markup.Node {
	doc := p.parts[appKind].doc
	if doc == nil {
		return markup.Node{}
	}
	return doc.Root().Child(extNS, name)
}

func (p *Properties) set(info field, old markup.Node, value string, typed bool) error {
	if value == "" {
		if old.IsZero() {
			return p.parts[info.kind].err
		}
		p.changed(info.kind)
		return old.Remove()
	}
	if !old.IsZero() {
		if old.Text() == value {
			return nil
		}
		p.changed(info.kind)
		return old.SetText(value)
	}
	root, err := p.root(info.kind)
	if err != nil {
		return err
	}
	prefix, decl := info.prefix, ""
	if info.kind == coreKind {
		prefix, decl = bind(root, prefix, info.space)
	} else {
		prefix = root.Prefix()
	}
	name := qualified(prefix, info.name)
	attrs := decl
	if typed {
		// The value of xsi:type is a qualified name, so both prefixes must be
		// bound.
		terms, d1 := bind(root, "dcterms", dctermsNS)
		xsi, d2 := bind(root, "xsi", xsiNS)
		if terms == info.prefix {
			d1 = ""
		}
		attrs += d1 + d2 + " " + xsi + `:type="` + terms + `:W3CDTF"`
	}
	p.changed(info.kind)
	_, err = root.AppendXML("<" + name + attrs + ">" + markup.Escape(value) + "</" + name + ">")
	return err
}

func qualified(prefix, local string) string {
	if prefix == "" {
		return local
	}
	return prefix + ":" + local
}

// bind makes prefix, or one like it, stand for space at the root, and returns
// it. When the root cannot take the declaration, decl is what the new element
// must carry.
func bind(root markup.Node, prefix, space string) (string, string) {
	for i := 0; ; i++ {
		try := prefix
		if i > 0 {
			try += strconv.Itoa(i)
		}
		uri, bound := root.LookupNamespace(try)
		switch {
		case bound && uri == space:
			return try, ""
		case bound:
			continue
		}
		if root.SetAttr(markup.XMLNSNamespace, try, space) == nil {
			return try, ""
		}
		return try, " xmlns:" + try + `="` + markup.Escape(space) + `"`
	}
}

// changed makes the part be written from its tree.
func (p *Properties) changed(k kind) {
	if q := &p.parts[k]; !q.dirty {
		q.part.SetSource(q.doc)
		q.dirty = true
	}
}

// root returns the root element of a part, creating part and relationship when
// there is none.
func (p *Properties) root(k kind) (markup.Node, error) {
	q := &p.parts[k]
	switch {
	case q.err != nil:
		return markup.Node{}, q.err
	case q.doc != nil:
		return q.doc.Root(), nil
	}
	info := kinds[k]
	space, types := info.namespace, vtNS
	if p.pkg.Strict() {
		space, types = info.strict, strictRoot+"docPropsVTypes"
	}
	var xml string
	switch k {
	case coreKind:
		xml = `<cp:coreProperties xmlns:cp="` + coreNS + `" xmlns:dc="` + dcNS + `" xmlns:dcterms="` + dctermsNS +
			`" xmlns:xsi="` + xsiNS + `"/>`
	default:
		xml = `<Properties xmlns="` + space + `" xmlns:vt="` + types + `"/>`
	}
	data := []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\r\n" + xml)
	doc, err := markup.Parse(data)
	if err != nil {
		return markup.Node{}, err
	}
	name := "/docProps/" + info.name + ".xml"
	for i := 1; p.pkg.Part(name) != nil && i < 1000; i++ {
		name = "/docProps/" + info.name + strconv.Itoa(i) + ".xml"
	}
	added, err := p.pkg.Add(name, info.contentType, data)
	if err != nil {
		return markup.Node{}, err
	}
	// A relationship of this type that points nowhere is taken over.
	rels := p.pkg.Relationships()
	if rel, ok := rels.First(info.rel); ok {
		rels.Remove(rel.ID)
	}
	rels.Add(info.rel, added)
	*q = part{part: added, doc: doc}
	return doc.Root(), nil
}

var timeLayouts = []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02T15:04Z07:00",
	"2006-01-02", "2006-01", "2006"}

// parseTime reads a W3CDTF date; one without a zone is read as UTC.
func parseTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func formatTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// Time returns a date property. It reports false when the property is absent
// or is not a date.
func (p *Properties) Time(f Field) (time.Time, bool) {
	s, ok := p.Get(f)
	if !ok {
		return time.Time{}, false
	}
	return parseTime(s)
}

// SetTime writes a date property, in UTC to the second; the zero time removes
// it.
func (p *Properties) SetTime(f Field, t time.Time) error {
	if t.IsZero() {
		return p.Set(f, "")
	}
	return p.Set(f, formatTime(t))
}
