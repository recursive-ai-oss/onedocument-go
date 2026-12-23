package odf

import (
	"bytes"
	"io"
	"iter"
	"os"
	"slices"
	"strings"
	"sync"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/internal/zipio"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/officecrypt"
)

// Option configures how a document is opened.
type Option interface{ apply(*config) }

type config struct {
	lim      diag.Limits
	password string
}

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits. A zero field keeps its default.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithPassword gives the password of an encrypted document. Without one the
// package of an encrypted document opens, and reading an encrypted entry fails
// with [diag.ErrPassword].
func WithPassword(p string) Option { return option(func(c *config) { c.password = p }) }

// Package is an OpenDocument file: a ZIP package or a flat XML document. It is
// safe for concurrent reads, not for concurrent changes.
type Package struct {
	mu   sync.Mutex
	lim  diag.Limits
	log  *diag.Log
	file *os.File

	mediaType string
	// A package.
	entries  []*entry
	byName   map[string]*entry
	manifest *markup.Document
	comment  string
	// A flat document, which is its only XML.
	flat     *markup.Document
	flatData []byte

	password string
	// encrypted means the entries are still as they were read, encrypted.
	encrypted bool
	// seal is the password the package is encrypted with when saved.
	seal   string
	random []officecrypt.Option
	// What the key derivations of the entries have cost so far.
	iterations, work int64
	// outer is the package an encrypted package was wrapped in: saving an
	// unchanged document writes it again.
	outer   *Package
	changed bool
}

type entry struct {
	name string
	zip  *zipio.Entry // nil for an entry that was added or replaced
	data []byte
	read bool // data holds the content
	tree *markup.Document
	enc  *encryption
}

// isDir reports an entry that only names a folder.
func (e *entry) isDir() bool { return strings.HasSuffix(e.name, "/") }

func formatError(code, part, msg string) error {
	return diag.NewError(diag.ErrFormat, code, diag.Location{Part: part}, msg)
}

func invalidError(code, part, msg string) error {
	return diag.NewError(diag.ErrInvalid, code, diag.Location{Part: part}, msg)
}

func (p *Package) repair(code, part, msg string) {
	p.log.Add(diag.Defect{Code: code, Severity: diag.Repaired, Message: msg, Location: diag.Location{Part: part}})
}

func newPackage(opts []Option) *Package {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	lim := c.lim.WithDefaults()
	return &Package{lim: lim, log: diag.NewLog(lim.MaxDefects), byName: map[string]*entry{}, password: c.password}
}

// isFlat tells XML from a ZIP file.
func isFlat(b []byte) bool {
	if bytes.HasPrefix(b, []byte{0xFF, 0xFE}) || bytes.HasPrefix(b, []byte{0xFE, 0xFF}) {
		return true
	}
	b = bytes.TrimLeft(bytes.TrimPrefix(b, []byte("\ufeff")), " \t\r\n")
	return len(b) > 0 && b[0] == '<'
}

// Open reads a document of the given size. r must stay usable while the
// Package is.
func Open(r io.ReaderAt, size int64, opts ...Option) (*Package, error) {
	p := newPackage(opts)
	head := make([]byte, min(size, 512))
	if n, err := r.ReadAt(head, 0); n < len(head) {
		return nil, err
	}
	if isFlat(head) {
		data, err := limits.ReadAll(io.NewSectionReader(r, 0, size), p.lim, diag.Location{})
		if err != nil {
			return nil, err
		}
		return p, p.openFlat(data)
	}
	return p, p.openZip(r, size)
}

// OpenBytes reads a document held in memory, which must not be changed while
// the Package is in use.
func OpenBytes(b []byte, opts ...Option) (*Package, error) {
	return Open(bytes.NewReader(b), int64(len(b)), opts...)
}

// OpenFile opens a document file. [Package.Close] closes it.
func OpenFile(path string, opts ...Option) (*Package, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err == nil {
		var p *Package
		if p, err = Open(f, st.Size(), opts...); err == nil {
			p.file = f
			return p, nil
		}
	}
	f.Close()
	return nil, err
}

// Close closes the file that [OpenFile] opened, after which entries not yet
// read cannot be.
func (p *Package) Close() error {
	if p.outer != nil {
		return p.outer.Close()
	}
	if p.file == nil {
		return nil
	}
	return p.file.Close()
}

func (p *Package) openFlat(data []byte) error {
	doc, err := markup.Parse(data, markup.WithLimits(p.lim))
	if err != nil {
		return err
	}
	root := doc.Root()
	if !root.Is(NSOffice, "document") {
		return formatError("odf.not-a-document", "", "the root element is not office:document")
	}
	p.flat, p.flatData = doc, data
	p.mediaType, _ = root.Attr(NSOffice, "mimetype")
	if p.mediaType == "" {
		p.repair("packaging.odf-no-mimetype", "", "office:mimetype is missing")
		p.mediaType = mediaFromBody(root)
	}
	return nil
}

func mediaFromBody(root markup.Node) string {
	switch root.Child(NSOffice, "body").FirstElement().LocalName() {
	case "spreadsheet":
		return MediaSpreadsheet
	case "presentation":
		return MediaPresentation
	}
	return MediaText
}

// safeName reports a name that stays inside the package (Part 2, 3.7).
func safeName(n string) bool {
	if n == "" || strings.HasPrefix(n, "/") || strings.ContainsAny(n, "\\\x00") {
		return false
	}
	return !slices.Contains(strings.Split(n, "/"), "..")
}

func (p *Package) openZip(r io.ReaderAt, size int64) error {
	z, err := zipio.NewReader(r, size, p.lim)
	if err != nil {
		return err
	}
	for _, d := range z.Damage() {
		p.log.Add(d)
	}
	p.comment = z.Comment()
	for _, ze := range z.Entries() {
		switch {
		case !safeName(ze.Name):
			p.repair("packaging.odf-unsafe-name", ze.Name, "an entry whose name leaves the package is ignored")
		case p.byName[ze.Name] != nil:
			p.repair("packaging.odf-duplicate-entry", ze.Name, "a second entry of the same name is ignored")
		default:
			e := &entry{name: ze.Name, zip: ze}
			p.entries = append(p.entries, e)
			p.byName[e.name] = e
		}
	}
	if e := p.byName[mimetypePart]; e != nil {
		data, err := p.load(e)
		if err != nil {
			return err
		}
		p.mediaType = strings.TrimSpace(string(data))
		if p.entries[0] != e || e.zip.Method != zipio.Store {
			p.repair("packaging.odf-mimetype-place", mimetypePart, "mimetype is not the first entry, stored")
		}
	}
	root, err := p.readManifest()
	if err != nil {
		return err
	}
	switch {
	case p.mediaType == "" && root != "":
		p.repair("packaging.odf-no-mimetype", "", "the mimetype entry is missing")
		p.mediaType = root
	case p.mediaType == "":
		if p.byName[ContentPart] == nil {
			return formatError("odf.not-opendocument", "", "the ZIP file is not an OpenDocument package")
		}
		p.repair("packaging.odf-no-mimetype", "", "the mimetype entry is missing")
		doc, err := p.XML(ContentPart)
		if err != nil {
			return err
		}
		p.mediaType = mediaFromBody(doc.Root())
	}
	if !strings.HasPrefix(p.mediaType, mediaBase) {
		return formatError("odf.not-opendocument", mimetypePart, "the media type is not one of OpenDocument")
	}
	return p.unlock()
}

// load returns the stored content of an entry. p.mu is held or the package is
// being opened.
func (p *Package) load(e *entry) ([]byte, error) {
	if !e.read {
		data, err := e.zip.ReadAll()
		if err != nil {
			return nil, err
		}
		e.data, e.read = data, true
	}
	return e.data, nil
}

// content returns what an entry holds, decrypted when the password is known.
func (p *Package) content(e *entry) ([]byte, error) {
	if e.enc == nil {
		return p.load(e)
	}
	if e.enc.plain != nil {
		return e.enc.plain, nil
	}
	return p.decrypt(e)
}

// MediaType returns the media type of the document, such as [MediaText].
func (p *Package) MediaType() string { return p.mediaType }

// Flat reports a flat XML document.
func (p *Package) Flat() bool { return p.flat != nil }

// Version returns office:version of the document, "" when it states none.
func (p *Package) Version() string {
	doc := p.flat
	if doc == nil {
		var err error
		if doc, err = p.XML(ContentPart); err != nil {
			return p.manifestVersion()
		}
	}
	v, _ := doc.Root().Attr(NSOffice, "version")
	return v
}

// Defects returns what was repaired while reading.
func (p *Package) Defects() []diag.Defect { return p.log.Defects() }

// File describes a file of a package.
type File struct {
	Name, MediaType string
}

// Files iterates over the files of the package in their order, leaving out
// mimetype, the manifest and folders. A flat document has none.
func (p *Package) Files() iter.Seq[File] {
	return func(yield func(File) bool) {
		types := map[string]string{}
		for _, m := range p.Manifest() {
			types[m.Path] = m.MediaType
		}
		p.mu.Lock()
		list := slices.Clone(p.entries)
		p.mu.Unlock()
		for _, e := range list {
			if e.name == mimetypePart || e.name == manifestPart || e.isDir() {
				continue
			}
			if !yield(File{e.name, types[e.name]}) {
				return
			}
		}
	}
}

// Read returns the content of a file of the package, which must not be
// changed. A missing file is an error matching [diag.ErrInvalid].
func (p *Package) Read(name string) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.byName[name]
	if e == nil {
		return nil, invalidError("odf.no-entry", name, "there is no such file in the package")
	}
	if e.tree != nil && e.tree.Modified() {
		return e.tree.Bytes(), nil
	}
	return p.content(e)
}

// Has reports whether the package holds a file of the name.
func (p *Package) Has(name string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.byName[name] != nil
}

// XML returns the lossless tree of an XML file of the package, such as
// [ContentPart]. Changes made to the tree are saved with the package. A flat
// document answers every name of the four parts with its one tree.
func (p *Package) XML(name string) (*markup.Document, error) {
	if p.flat != nil {
		return p.flat, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.byName[name]
	if e == nil {
		if p.encrypted && p.password == "" && p.byName[wrappedPart] != nil {
			return nil, passwordRequired(name)
		}
		return nil, formatError("odf.no-part", name, "the package has no "+name)
	}
	if e.tree == nil {
		data, err := p.content(e)
		if err != nil {
			return nil, err
		}
		doc, err := markup.Parse(data, markup.WithLimits(p.lim), markup.WithPart(name))
		if err != nil {
			return nil, err
		}
		e.tree = doc
	}
	return e.tree, nil
}

// Elements returns the children of the document roots that have the office
// name, such as "automatic-styles", from content.xml, styles.xml, meta.xml and
// settings.xml in that order, or from the one root of a flat document. A part
// that is absent is passed over; one that cannot be read is an error.
func (p *Package) Elements(local string) ([]markup.Node, error) {
	var out []markup.Node
	add := func(doc *markup.Document) {
		for n := range doc.Root().Elements() {
			if n.Is(NSOffice, local) {
				out = append(out, n)
			}
		}
	}
	if p.flat != nil {
		add(p.flat)
		return out, nil
	}
	for _, name := range []string{ContentPart, StylesPart, MetaPart, SettingsPart} {
		if !p.Has(name) {
			continue
		}
		doc, err := p.XML(name)
		if err != nil {
			return nil, err
		}
		add(doc)
	}
	return out, nil
}

// Body returns the element that holds the content of the document:
// office:text, office:spreadsheet or office:presentation.
func (p *Package) Body() (markup.Node, error) {
	doc := p.flat
	if doc == nil {
		var err error
		if doc, err = p.XML(ContentPart); err != nil {
			return markup.Node{}, err
		}
	}
	n := doc.Root().Child(NSOffice, "body").FirstElement()
	if n.IsZero() {
		return n, formatError("odf.no-body", ContentPart, "the document has no body")
	}
	return n, nil
}

// Set adds a file to the package or replaces one, and lists it in the manifest
// with the media type. The data is kept and must not be changed. A name that
// ends in a slash lists a folder, such as that of an embedded object, with the
// media type of what it holds; it takes no data.
func (p *Package) Set(name, mediaType string, data []byte) error {
	if p.flat != nil {
		return invalidError("odf.flat", name, "a flat document holds no files")
	}
	folder := strings.HasSuffix(name, "/")
	if !safeName(strings.TrimSuffix(name, "/")) || name == mimetypePart || name == manifestPart || folder && len(data) > 0 {
		return invalidError("odf.entry-name", name, "not a name a file of the package can have")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.encrypted {
		if err := p.unseal(); err != nil {
			return err
		}
	}
	if folder {
		p.changed = true
		return p.list(name, mediaType)
	}
	e := p.byName[name]
	if e == nil {
		if len(p.entries) >= p.lim.MaxParts {
			return limits.Exceeded("MaxParts", int64(p.lim.MaxParts), diag.Location{Part: name})
		}
		e = &entry{name: name}
		p.entries = append(p.entries, e)
		p.byName[name] = e
	}
	e.zip, e.tree, e.data, e.read = nil, nil, data, true
	p.changed = true
	return p.list(name, mediaType)
}

// Remove deletes a file of the package and its line in the manifest, and
// reports whether it did. From an encrypted package it needs the password.
func (p *Package) Remove(name string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.byName[name] == nil || name == mimetypePart || name == manifestPart || p.encrypted && p.unseal() != nil {
		return false
	}
	// Unwrapping an encrypted package replaces its entries.
	e := p.byName[name]
	if e == nil {
		return false
	}
	delete(p.byName, name)
	p.entries = slices.DeleteFunc(p.entries, func(x *entry) bool { return x == e })
	p.changed = true
	p.unlist(name)
	return true
}

// New returns a package of an empty document of the media type, one of the
// Media constants, in version 1.3.
func New(mediaType string, opts ...Option) (*Package, error) {
	if !strings.HasPrefix(mediaType, mediaBase) || strings.ContainsAny(mediaType, `"<&`) {
		return nil, invalidError("odf.media-type", "", "not a media type of OpenDocument")
	}
	p := newPackage(opts)
	p.mediaType, p.changed = mediaType, true
	body := bodyElement(mediaType)
	root := func(kind, inner string) []byte {
		return []byte(xmlHeader + "<office:" + kind + Declarations() + ` office:version="1.3">` + inner + "</office:" + kind + ">")
	}
	inner := ""
	switch body {
	case "spreadsheet":
		inner = `<table:table table:name="Sheet1"><table:table-column/><table:table-row><table:table-cell/></table:table-row></table:table>`
	}
	p.entries = []*entry{{name: mimetypePart, data: []byte(mediaType), read: true}}
	p.byName[mimetypePart] = p.entries[0]
	manifest, err := markup.Parse([]byte(xmlHeader + `<manifest:manifest xmlns:manifest="` + NSManifest +
		`" manifest:version="1.3"><manifest:file-entry manifest:full-path="/" manifest:version="1.3" manifest:media-type="` +
		mediaType + `"/></manifest:manifest>`))
	if err != nil {
		return nil, err
	}
	p.manifest = manifest
	m := &entry{name: manifestPart, read: true, tree: manifest}
	p.entries = append(p.entries, m)
	p.byName[manifestPart] = m
	styles := "<office:styles/><office:automatic-styles/><office:master-styles/>"
	if body != "spreadsheet" {
		styles = `<office:styles/><office:automatic-styles><style:page-layout style:name="pm1"/></office:automatic-styles>` +
			`<office:master-styles><style:master-page style:name="Standard" style:page-layout-name="pm1"/></office:master-styles>`
	}
	for _, f := range []struct {
		name string
		data []byte
	}{
		{ContentPart, root("document-content", "<office:body><office:"+body+">"+inner+"</office:"+body+"></office:body>")},
		{StylesPart, root("document-styles", styles)},
	} {
		if err := p.Set(f.name, "text/xml", f.data); err != nil {
			return nil, err
		}
	}
	return p, nil
}

const xmlHeader = `<?xml version="1.0" encoding="UTF-8"?>` + "\n"
