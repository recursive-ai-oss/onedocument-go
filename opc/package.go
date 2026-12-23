// Package opc reads and writes Open Packaging Conventions packages (ECMA-376
// Part 2), the containers of Office Open XML documents, both as zip files and
// as Flat OPC XML.
//
// Listing the parts. Close a Package that OpenFile opened.
//
//	pkg, err := opc.OpenFile("report.docx")
//	if err != nil {
//		return err
//	}
//	defer pkg.Close()
//	for part := range pkg.Parts() {
//		fmt.Println(part.Name(), part.ContentType())
//	}
//
// A [Package] keeps everything it was given. What is not changed is written
// back as it was: an untouched zip entry is copied with its compressed bytes,
// in its place, and items that are not valid parts are kept although they are
// not exposed. Opening reads the zip directory, the content types and the
// package relationships; parts are read when asked for.
//
// Reading is tolerant: what can be repaired or skipped is, and is listed by
// [Package.Defects].
//
// A Package may be read by several goroutines at once, but not while one of
// them changes it.
package opc

import (
	"bytes"
	"errors"
	"io"
	"iter"
	"os"
	"slices"
	"strings"
	"sync"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/internal/xmltok"
	"recursiveai.org/go/onedocument/internal/zipio"
)

type config struct{ lim diag.Limits }

// Option configures [Open] and [New].
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits; the default is the zero [diag.Limits].
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

type itemKind uint8

const (
	partItem  itemKind = iota // a part
	typesItem                 // the content types stream
	relsItem                  // a relationships part
	otherItem                 // kept as stored, not exposed
)

// item is one stored thing, in the order it is written.
type item struct {
	kind  itemKind
	name  string       // part name, normalised
	entry *zipio.Entry // where it came from in a zip, or nil
	flat  []byte       // where it came from in a Flat OPC document, or nil
	data  []byte       // content that does not come from entry
	part  *Part        // for partItem
}

// source is the input of a package, which SaveFile may replace.
type source struct {
	mu sync.RWMutex
	r  io.ReaderAt
}

func (s *source) ReadAt(p []byte, off int64) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.r.ReadAt(p, off)
}

// Package is an open package.
type Package struct {
	edits   uint64 // parts added or replaced
	lim     diag.Limits
	log     *diag.Log
	src     *source
	size    int64
	file    *os.File // opened by OpenFile
	comment string
	items   []*item
	parts   map[string]*Part // by key
	rels    map[string]*item // relationships parts, by the key of their owner
	folders map[string]bool  // the names part names pass through; nil until needed
	types   contentTypes
	flat    *flatSource // non-nil when the input was Flat OPC
	changed bool
	mu      sync.Mutex // guards loaded
	loaded  map[string]*Relationships
}

// New returns an empty package.
func New(opts ...Option) *Package {
	p := newPackage(opts)
	p.changed = true
	p.types.add(typeEntry{key: "rels", value: relationshipsType})
	p.types.add(typeEntry{key: "xml", value: "application/xml"})
	p.items = []*item{{kind: typesItem, name: contentTypesName}}
	return p
}

func newPackage(opts []Option) *Package {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	c.lim = c.lim.WithDefaults()
	return &Package{lim: c.lim, log: diag.NewLog(c.lim.MaxDefects), parts: map[string]*Part{},
		rels: map[string]*item{}, loaded: map[string]*Relationships{}}
}

var compoundMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// Open reads a package of the given size. r is read as parts are asked for and
// must stay usable while the Package is.
func Open(r io.ReaderAt, size int64, opts ...Option) (*Package, error) {
	p := newPackage(opts)
	p.src, p.size = &source{r: r}, size
	head := make([]byte, min(max(size, 0), 512))
	if n, err := r.ReadAt(head, 0); n < len(head) && err != nil {
		return nil, err
	}
	switch {
	case bytes.HasPrefix(head, compoundMagic):
		return nil, notAPackage("the input is a compound file (encrypted, or a binary format)", nil)
	case looksLikeXML(head):
		if size > p.lim.MaxPartSize {
			return nil, limits.Exceeded("MaxPartSize", p.lim.MaxPartSize, diag.Location{})
		}
		data, err := limits.ReadAll(io.NewSectionReader(r, 0, size), p.lim, diag.Location{})
		if err != nil {
			return nil, err
		}
		if err := p.readFlat(data); err != nil {
			return nil, err
		}
	default:
		zr, err := zipio.NewReader(p.src, size, p.lim)
		if err != nil {
			if errors.Is(err, diag.ErrFormat) && !bytes.HasPrefix(head, []byte("PK")) {
				return nil, notAPackage("the input is neither a zip nor a Flat OPC document", err)
			}
			return nil, err
		}
		if err := p.readZip(zr); err != nil {
			return nil, err
		}
	}
	if _, err := p.relationships(""); err != nil {
		return nil, err
	}
	for _, part := range p.parts {
		if part.contentType == "" {
			if part.contentType = p.types.lookup(part.name); part.contentType == "" {
				p.defect("packaging.missing-content-type", diag.Repaired, part.name, "the part has no content type")
			}
		}
	}
	return p, nil
}

// OpenBytes reads a package held in memory, which must not be changed while the
// Package is in use.
func OpenBytes(b []byte, opts ...Option) (*Package, error) {
	return Open(bytes.NewReader(b), int64(len(b)), opts...)
}

// OpenFile opens a package file. Close releases it.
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

// Close releases the file opened by [OpenFile]; parts not yet read become
// unreadable. It does nothing for other packages.
func (p *Package) Close() error {
	if p.file == nil {
		return nil
	}
	f := p.file
	p.file = nil
	return f.Close()
}

func notAPackage(msg string, err error) error {
	e := diag.NewError(diag.ErrFormat, "packaging.not-a-package", diag.Location{}, msg)
	e.Err = err
	return e
}

func looksLikeXML(head []byte) bool {
	enc, bom := xmltok.Detect(head)
	text := head[bom:]
	if enc == xmltok.UTF16LE || enc == xmltok.UTF16BE {
		text, _, _ = xmltok.DecodeUTF16(text[:len(text)&^1], enc)
	}
	text = bytes.TrimLeft(text, " \t\r\n")
	return len(text) > 0 && text[0] == '<'
}

func (p *Package) defect(code string, sev diag.Severity, part, msg string) {
	p.log.Add(diag.Defect{Code: code, Severity: sev, Message: msg, Location: diag.Location{Part: part}})
}

// Defects returns what was repaired or dropped while reading, so far:
// relationships parts are checked when they are first used.
func (p *Package) Defects() []diag.Defect { return p.log.Defects() }

func (p *Package) readZip(zr *zipio.Reader) error {
	p.comment = zr.Comment()
	for _, d := range zr.Damage() {
		p.log.Add(d)
	}
	var types *item
	for _, e := range zr.Entries() {
		if e.Name == "" || strings.IndexByte(e.Name, 0) >= 0 {
			p.defect("packaging.invalid-part-name", diag.Dropped, "", "an entry with an unusable name was left out")
			continue
		}
		it := &item{kind: otherItem, name: "/" + e.Name, entry: e}
		p.items = append(p.items, it)
		name := normalize("/" + e.Name)
		p.checkEscapes("/"+e.Name, name)
		switch {
		case isPiece(name):
			p.defect("packaging.interleaved-part", diag.Dropped, name, "pieces of interleaved parts are not assembled")
		case key(name) == key(contentTypesName):
			if types != nil {
				p.defect("packaging.duplicate-part-name", diag.Dropped, name, "the content types appear twice")
				continue
			}
			it.kind, it.name, types = typesItem, name, it
		case strings.HasSuffix(name, "/") && e.Size == 0:
			// A folder item is how some zip tools work, not a part and not damage.
		case !ValidName(name):
			p.defect("packaging.invalid-part-name", diag.Dropped, name, "the entry is not a part")
		default:
			p.place(it, name, "")
		}
	}
	if types == nil {
		return diag.NewError(diag.ErrFormat, "packaging.missing-content-types", diag.Location{Part: contentTypesName}, "the package has no content types")
	}
	data, err := types.entry.ReadAll()
	if err != nil {
		return err
	}
	return p.readContentTypes(data)
}

// checkEscapes reports a stored name that was read by decoding escapes it
// should not have had.
func (p *Package) checkEscapes(stored, name string) {
	if encodedUnreserved(stored) {
		p.defect("packaging.invalid-part-name", diag.Repaired, name, "the name percent-encodes unreserved characters")
	}
}

// place files a stored item as a part or a relationships part.
func (p *Package) place(it *item, name, contentType string) {
	if owner, ok := relationshipsOwner(name); ok {
		if _, dup := p.rels[key(owner)]; dup {
			p.defect("packaging.duplicate-part-name", diag.Dropped, name, "a relationships part appears twice")
			return
		}
		it.kind, it.name = relsItem, name
		p.rels[key(owner)] = it
		return
	}
	if old := p.parts[key(name)]; old != nil {
		code, msg := "packaging.duplicate-part-name", "a part name appears twice; the first is used"
		if old.name != name {
			code, msg = "packaging.part-name-case-collision", "part names differ only in case; the first is used"
		}
		p.defect(code, diag.Dropped, name, msg)
		return
	}
	it.kind, it.name = partItem, name
	it.part = &Part{pkg: p, item: it, name: name, contentType: contentType}
	p.parts[key(name)] = it.part
}

// Part returns the part with the given name, or nil. Part names are compared
// without regard to ASCII case.
func (p *Package) Part(name string) *Part { return p.parts[key(normalize(name))] }

// Parts iterates over the parts in the order they are stored. Relationships
// parts and the content types are not parts; see [Package.Relationships] and
// [Part.ContentType].
func (p *Package) Parts() iter.Seq[*Part] {
	return func(yield func(*Part) bool) {
		for _, it := range slices.Clone(p.items) {
			if it.kind == partItem && !yield(it.part) {
				return
			}
		}
	}
}

// Add creates a part. The name is absolute, such as "/word/styles.xml", and
// must not be in use; it may not percent-encode unreserved characters. data is
// retained.
func (p *Package) Add(name, contentType string, data []byte) (*Part, error) {
	// The name as given is checked too: reading repairs escapes that a new
	// part may not have.
	given := name
	name = normalize(name)
	_, isRels := relationshipsOwner(name)
	bad := func(msg string) (*Part, error) {
		return nil, diag.NewError(diag.ErrInvalid, "packaging.invalid-part", diag.Location{Part: name}, msg)
	}
	switch {
	case encodedUnreserved(given), !ValidName(name) || isRels || key(name) == key(contentTypesName) || isPiece(name):
		return bad("not a name a part can have")
	case p.parts[key(name)] != nil:
		return bad("the part already exists")
	case p.derived(key(name)):
		return bad("one part name cannot be another with segments added")
	case contentType == "" || !xmltok.ValidString(contentType):
		return bad("a content type is required")
	case len(p.parts) >= p.lim.MaxParts:
		return nil, limits.Exceeded("MaxParts", int64(p.lim.MaxParts), diag.Location{Part: name})
	}
	it := &item{data: data}
	p.place(it, name, contentType)
	it.part.modified = true
	p.edits++
	p.items = append(p.items, it)
	p.types.set(name, contentType)
	p.addFolders(key(name))
	p.changed = true
	return it.part, nil
}

// derived reports whether the name with key k extends, or is extended by, the
// name of a part (ECMA-376 Part 2, 6.2.2.3).
func (p *Package) derived(k string) bool {
	if p.folders == nil {
		p.folders = map[string]bool{}
		for name := range p.parts {
			p.addFolders(name)
		}
	}
	if p.folders[k] {
		return true
	}
	for i := strings.LastIndexByte(k, '/'); i > 0; i = strings.LastIndexByte(k[:i], '/') {
		if p.parts[k[:i]] != nil {
			return true
		}
	}
	return false
}

func (p *Package) addFolders(k string) {
	if p.folders == nil {
		return
	}
	for i := strings.LastIndexByte(k, '/'); i > 0; i = strings.LastIndexByte(k[:i], '/') {
		p.folders[k[:i]] = true
	}
}

// Remove deletes a part, its content type override and its relationships, and
// reports whether it existed. Relationships that point to it are left alone.
func (p *Package) Remove(name string) bool {
	k := key(normalize(name))
	part := p.parts[k]
	if part == nil {
		return false
	}
	delete(p.parts, k)
	p.folders = nil
	rels := p.rels[k]
	delete(p.rels, k)
	p.mu.Lock()
	delete(p.loaded, k)
	p.mu.Unlock()
	p.items = slices.DeleteFunc(p.items, func(it *item) bool { return it == part.item || it == rels })
	p.types.remove(part.name)
	part.pkg = nil
	p.changed = true
	return true
}

// MainPart returns the target of the package's officeDocument relationship, or
// nil.
func (p *Package) MainPart() *Part {
	r := p.Relationships()
	rel, ok := r.First(officeDocumentType)
	if !ok {
		return nil
	}
	return r.Part(rel)
}

// Strict reports whether the package is of the Strict conformance class, as
// told by the type of its officeDocument relationship.
func (p *Package) Strict() bool {
	rel, ok := p.Relationships().First(officeDocumentType)
	return ok && strings.HasPrefix(rel.Type, "http://purl.oclc.org/ooxml/")
}

// Flat reports whether the package was read from Flat OPC, which is the form
// [Package.WriteTo] then writes.
func (p *Package) Flat() bool { return p.flat != nil }

// Edits returns a count that grows each time a part is added or given new
// content. A caller compares two counts to learn whether anything changed in
// between, such as since it last wrote the package.
func (p *Package) Edits() uint64 { return p.edits }

// Modified reports whether the package has been changed since it was opened.
func (p *Package) Modified() bool {
	if p.changed {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, r := range p.loaded {
		if r.changed {
			return true
		}
	}
	return false
}

// OmittedDefects returns how many defects were counted but not kept, once
// [diag.Limits.MaxDefects] were.
func (p *Package) OmittedDefects() int { return p.log.Omitted() }

// Part is one part of a package.
type Part struct {
	pkg         *Package // nil once removed
	item        *item
	name        string
	contentType string
	writer      io.WriterTo // content produced when the package is written
	modified    bool        // the content is not what was read
}

// Name returns the part name, such as "/word/document.xml".
func (q *Part) Name() string { return q.name }

// ContentType returns the media type of the part, "" if the package gives none.
func (q *Part) ContentType() string { return q.contentType }

// SetContentType changes the media type of the part.
func (q *Part) SetContentType(t string) error {
	if q.pkg == nil || t == "" || !xmltok.ValidString(t) {
		return diag.NewError(diag.ErrInvalid, "packaging.invalid-part", diag.Location{Part: q.name}, "the content type cannot be set")
	}
	if t != q.contentType {
		q.contentType = t
		q.pkg.types.set(q.name, t)
		q.pkg.changed = true
		q.pkg.edits++
	}
	return nil
}

// Modified reports whether the content of the part is not what was read: it
// was replaced, or the part was added. A changed content type does not count.
func (q *Part) Modified() bool { return q.modified }

// Data returns the content of the part. The slice must not be modified; to
// change the part use [Part.SetData].
func (q *Part) Data() ([]byte, error) {
	switch {
	case q.writer != nil:
		var b bytes.Buffer
		if _, err := q.writer.WriteTo(&b); err != nil {
			return nil, err
		}
		return b.Bytes(), nil
	case q.item.data != nil || q.item.entry == nil:
		return q.item.data, nil
	}
	return q.item.entry.ReadAll()
}

// Open returns the content of the part as a stream, for parts too large to hold
// in memory.
func (q *Part) Open() (io.ReadCloser, error) {
	if q.writer == nil && q.item.data == nil && q.item.entry != nil {
		return q.item.entry.Open()
	}
	data, err := q.Data()
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (q *Part) replace(data []byte, w io.WriterTo) {
	q.item.data, q.item.flat, q.writer = data, nil, w
	q.modified = true
	if data == nil && w == nil {
		q.item.data = []byte{}
	}
	if q.pkg != nil {
		q.pkg.changed = true
		q.pkg.edits++
	}
}

// SetData replaces the content of the part. data is retained.
func (q *Part) SetData(data []byte) { q.replace(data, nil) }

// SetSource replaces the content of the part with what w writes each time the
// package is written, so that large content need not be held as bytes.
func (q *Part) SetSource(w io.WriterTo) { q.replace(nil, w) }
