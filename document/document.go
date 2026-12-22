package document

import (
	"context"
	"io"
	"strings"
	"sync"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

type config struct {
	lim diag.Limits
}

// Option configures [Open] and [New].
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits; the default is the zero [diag.Limits].
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	c.lim = c.lim.WithDefaults()
	return c
}

// Document is an open word-processing document.
type Document struct {
	pkg  *opc.Package
	main *opc.Part
	lim  diag.Limits
	log  *diag.Log

	reported sync.Map // the defects already recorded by once

	mu     sync.Mutex // guards what is below
	trees  map[*opc.Part]*tree
	parsed []*tree // in the order parsed
	cache  *cache

	properties *docprops.Properties
}

// tree is a parsed part.
type tree struct {
	part    *opc.Part
	doc     *markup.Document
	err     error
	flushed uint64 // the version last written to the part
}

var mainTypes = map[string]format.Format{
	ctBase + "document.main+xml":                                     format.DOCX,
	ctBase + "template.main+xml":                                     format.DOTX,
	"application/vnd.ms-word.document.macroEnabled.main+xml":         format.DOCM,
	"application/vnd.ms-word.template.macroEnabledTemplate.main+xml": format.DOTM,
}

func formatOf(p *opc.Part) (format.Format, bool) {
	ct := p.ContentType()
	for k, f := range mainTypes {
		if strings.EqualFold(k, ct) {
			return f, true
		}
	}
	// A main part without an override is told by where it is.
	if (ct == "" || ct == "application/xml") && strings.HasPrefix(strings.ToLower(p.Name()), "/word/") {
		return format.DOCX, true
	}
	return format.Unknown, false
}

// Open reads a document of the given size. r is read as parts are asked for and
// must stay usable while the Document is. It is the caller's: [Document.Close]
// does not close it. Only the package structure is read
// here: each part is parsed when something first needs it.
//
// A package that is not a word-processing document fails with an error matching
// [diag.ErrFormat].
func Open(r io.ReaderAt, size int64, opts ...Option) (*Document, error) {
	c := newConfig(opts)
	pkg, err := opc.Open(r, size, opc.WithLimits(c.lim))
	if err != nil {
		return nil, err
	}
	return fromPackage(pkg, c)
}

// OpenBytes reads a document held in memory, which must not be changed while the
// Document is in use.
func OpenBytes(b []byte, opts ...Option) (*Document, error) {
	c := newConfig(opts)
	pkg, err := opc.OpenBytes(b, opc.WithLimits(c.lim))
	if err != nil {
		return nil, err
	}
	return fromPackage(pkg, c)
}

// OpenFile opens a document file. [Document.Close] closes it.
func OpenFile(path string, opts ...Option) (*Document, error) {
	c := newConfig(opts)
	pkg, err := opc.OpenFile(path, opc.WithLimits(c.lim))
	if err != nil {
		return nil, err
	}
	d, err := fromPackage(pkg, c)
	if err != nil {
		pkg.Close()
		return nil, err
	}
	return d, nil
}

func fromPackage(pkg *opc.Package, c config) (*Document, error) {
	main := pkg.MainPart()
	if main == nil {
		return nil, diag.NewError(diag.ErrFormat, "docx.no-main-part", diag.Location{}, "the package has no main part")
	}
	if _, ok := formatOf(main); !ok {
		return nil, diag.NewError(diag.ErrFormat, "docx.not-word-processing", diag.Location{Part: main.Name()},
			"the package is not a word-processing document: its main part is "+main.ContentType())
	}
	return &Document{pkg: pkg, main: main, lim: c.lim, log: diag.NewLog(c.lim.MaxDefects), trees: map[*opc.Part]*tree{}}, nil
}

// Package returns the package below the document. Parts the document has parsed
// are written from its trees: change those through the document, not with
// [opc.Part.SetData].
func (d *Document) Package() *opc.Package { return d.pkg }

// Format returns format.DOCX, DOCM, DOTX or DOTM, as the content type of the
// main part says.
func (d *Document) Format() format.Format {
	f, _ := formatOf(d.main)
	return f
}

// SetFormat changes the kind of document. It fails with [diag.ErrInvalid] for
// anything but DOCX, DOCM, DOTX and DOTM, and for a format without macros while
// the document holds a macro project.
func (d *Document) SetFormat(f format.Format) error {
	for ct, g := range mainTypes {
		if g != f {
			continue
		}
		if f == format.DOCX || f == format.DOTX {
			if rels, err := d.main.Relationships(); err == nil {
				if _, ok := rels.First("http://schemas.microsoft.com/office/2006/relationships/vbaProject"); ok {
					return invalid("docx.has-macros", "a document with a macro project must keep a macro-enabled format")
				}
			}
		}
		return d.main.SetContentType(ct)
	}
	return invalid("docx.format", "not a word-processing package format: "+f.String())
}

func invalid(code, msg string) error {
	return diag.NewError(diag.ErrInvalid, code, diag.Location{}, msg)
}

// Defects returns what was repaired or dropped while reading, so far. Parts are
// checked as they are first used.
func (d *Document) Defects() []diag.Defect {
	return append(d.pkg.Defects(), d.log.Defects()...)
}

func (d *Document) defect(code string, sev diag.Severity, subject, msg string) {
	var at diag.Location
	if strings.HasPrefix(subject, "/") {
		at.Part = subject
	}
	d.log.Add(diag.Defect{Code: code, Severity: sev, Message: msg, Location: at})
}

// Close closes the file that [OpenFile] opened, after which parts not yet read
// cannot be. It closes nothing that the caller passed in.
func (d *Document) Close() error { return d.pkg.Close() }

// parse returns the tree of a part, parsing it on first use. An error is
// remembered and returned again.
func (d *Document) parse(p *opc.Part) (*markup.Document, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	t := d.trees[p]
	if t == nil {
		t = &tree{part: p}
		data, err := p.Data()
		if err == nil {
			t.doc, err = markup.Parse(data, markup.WithLimits(d.lim), markup.WithPart(p.Name()))
		}
		t.err = err
		d.trees[p] = t
		if err == nil {
			d.parsed = append(d.parsed, t)
		}
	}
	return t.doc, t.err
}

// mainRoot returns the w:document element.
func (d *Document) mainRoot() (markup.Node, error) {
	doc, err := d.parse(d.main)
	if err != nil {
		return markup.Node{}, err
	}
	root := doc.Root()
	if !isW(root, "document") {
		return markup.Node{}, diag.NewError(diag.ErrFormat, "docx.wrong-root", diag.At(d.main.Name(), 0),
			"the main part is not a WordprocessingML document")
	}
	return root, nil
}

// emptyBody gives a main part without w:body one to add to. That alone is not
// an edit: the part is written only if something is put in it.
func (d *Document) emptyBody(root markup.Node) (markup.Node, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if body := root.Child(nsW, "body"); !body.IsZero() {
		return body, nil
	}
	t := d.trees[d.main]
	clean := t.doc.Version() == t.flushed
	body, err := root.AppendXML(writer(root).el("body", ""))
	if clean && err == nil {
		t.flushed = t.doc.Version()
	}
	return body, err
}

// related returns the first part the main part points to with a relationship of
// the type, or nil.
func (d *Document) related(kind string) *opc.Part {
	rels, err := d.main.Relationships()
	if err != nil {
		d.defect("docx.relationships-unreadable", diag.Dropped, d.main.Name(), err.Error())
		return nil
	}
	for rel := range rels.ByType(relBase + kind) {
		if p := rels.Part(rel); p != nil {
			return p
		}
	}
	return nil
}

// root returns the root element of a secondary part, which must have the given
// name. A part that cannot be read is a defect and reads as absent.
func (d *Document) root(p *opc.Part, local string) markup.Node {
	if p == nil {
		return markup.Node{}
	}
	doc, err := d.parse(p)
	if err == nil {
		if r := doc.Root(); isW(r, local) || local == "" {
			return r
		}
	}
	msg := "the part does not hold w:" + local
	if err != nil {
		msg = err.Error()
	}
	d.once("docx.part-unreadable", p.Name(), msg)
	return markup.Node{}
}

// once records a dropped defect unless the same code and subject already have
// one.
func (d *Document) once(code, subject, msg string) {
	if _, seen := d.reported.LoadOrStore([2]string{code, subject}, true); !seen {
		d.defect(code, diag.Dropped, subject, msg)
	}
}

// secondary returns the root of the part of the given relationship type, such
// as "styles", whose root element is local.
func (d *Document) secondary(kind, local string) markup.Node {
	return d.root(d.related(kind), local)
}

var partInfo = map[string]struct{ file, contentType, root string }{
	"styles":    {"styles", ctBase + "styles+xml", "styles"},
	"numbering": {"numbering", ctBase + "numbering+xml", "numbering"},
	"settings":  {"settings", ctBase + "settings+xml", "settings"},
	"header":    {"header", ctBase + "header+xml", "hdr"},
	"footer":    {"footer", ctBase + "footer+xml", "ftr"},
}

const xmlHeader = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\r\n"

const rootNamespaces = ` xmlns:w="` + nsW + `" xmlns:r="` + nsR + `"`

// addPart creates a part of the kind beside the main part, related to it.
func (d *Document) addPart(kind, inner string, numbered bool) (*opc.Part, opc.Relationship, error) {
	info := partInfo[kind]
	rels, err := d.main.Relationships()
	if err != nil {
		return nil, opc.Relationship{}, err
	}
	dir := d.main.Name()[:strings.LastIndexByte(d.main.Name(), '/')+1]
	name := dir + info.file + ".xml"
	for i := 1; numbered || d.pkg.Part(name) != nil; i++ {
		name = dir + info.file + itoa(i) + ".xml"
		if d.pkg.Part(name) == nil {
			break
		}
	}
	data := xmlHeader + "<w:" + info.root + rootNamespaces + ">" + inner + "</w:" + info.root + ">"
	p, err := d.pkg.Add(name, info.contentType, []byte(data))
	if err != nil {
		return nil, opc.Relationship{}, err
	}
	return p, rels.Add(relBase+kind, p), nil
}

// ensurePart returns the root of the part of the kind, creating the part with
// inner as its content if the document has none.
func (d *Document) ensurePart(kind, inner string) (markup.Node, error) {
	p := d.related(kind)
	if p == nil {
		var err error
		if p, _, err = d.addPart(kind, inner, false); err != nil {
			return markup.Node{}, err
		}
	}
	doc, err := d.parse(p)
	if err != nil {
		return markup.Node{}, err
	}
	if r := doc.Root(); isW(r, partInfo[kind].root) {
		return r, nil
	}
	return markup.Node{}, diag.NewError(diag.ErrFormat, "docx.wrong-root", diag.At(p.Name(), 0),
		"the part does not hold w:"+partInfo[kind].root)
}

// flush hands the edited trees to their parts.
func (d *Document) flush() error {
	if err := d.syncTextBoxes(); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, t := range d.parsed {
		if v := t.doc.Version(); v != t.flushed {
			t.part.SetData(t.doc.Bytes())
			t.flushed = v
		}
	}
	return nil
}

// WriteTo writes the document in the form it was read from: a zip package, or
// Flat OPC. Parts that were not edited are copied as they are. w is not closed.
func (d *Document) WriteTo(w io.Writer) (int64, error) {
	return d.WriteToContext(context.Background(), w)
}

// WriteToContext is [Document.WriteTo], abandoned between parts when ctx is
// done, with the error of ctx. What was already written to w stays there, and w
// is not closed.
func (d *Document) WriteToContext(ctx context.Context, w io.Writer) (int64, error) {
	if err := d.flush(); err != nil {
		return 0, err
	}
	return d.pkg.WriteToContext(ctx, w)
}

// WriteZipTo is [Document.WriteTo] as a zip package, whatever form the document
// was read from.
func (d *Document) WriteZipTo(w io.Writer) (int64, error) {
	if err := d.flush(); err != nil {
		return 0, err
	}
	return d.pkg.WriteZipTo(w)
}

// WriteFlatTo is [Document.WriteTo] as a Flat OPC file, one XML document that
// holds every part.
func (d *Document) WriteFlatTo(w io.Writer) (int64, error) {
	if err := d.flush(); err != nil {
		return 0, err
	}
	return d.pkg.WriteFlatTo(w)
}

// SaveFile writes the document to a temporary file beside path and renames it
// over path, so a failure leaves an existing file as it was.
func (d *Document) SaveFile(path string) error {
	return d.SaveFileContext(context.Background(), path)
}

// SaveFileContext is [Document.SaveFile], abandoned when ctx is done, with the
// error of ctx; the file at path is then left as it was.
func (d *Document) SaveFileContext(ctx context.Context, path string) error {
	if err := d.flush(); err != nil {
		return err
	}
	return d.pkg.SaveFileContext(ctx, path)
}

// generation changes whenever any parsed part is edited.
func (d *Document) generation() uint64 {
	var g uint64
	for _, t := range d.parsed {
		g += t.doc.Version()
	}
	return g
}

// Properties returns the title, author, dates and other properties of the
// document. They are read on first use, and edits to them are saved with the
// document.
func (d *Document) Properties() (*docprops.Properties, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.properties == nil {
		p, err := docprops.Open(d.pkg, docprops.WithLimits(d.lim))
		if err != nil {
			return nil, err
		}
		d.properties = p
	}
	return d.properties, nil
}

// EvenAndOddHeaders reports whether even pages have their own headers and
// footers.
func (d *Document) EvenAndOddHeaders() bool {
	return onChild(d.secondary("settings", "settings"), "evenAndOddHeaders")
}

// SetEvenAndOddHeaders sets whether even pages have their own headers and
// footers, creating the settings part if needed.
func (d *Document) SetEvenAndOddHeaders(on bool) error {
	if !on && d.related("settings") == nil {
		return nil
	}
	root, err := d.ensurePart("settings", "")
	if err != nil {
		return err
	}
	if !on {
		return removeAll(root, "evenAndOddHeaders")
	}
	return replaceSetting(root, "evenAndOddHeaders", writer(root).el("evenAndOddHeaders", ""))
}

// replaceSetting is replaceChild for w:settings, whose sequence is long: an
// element listed after defaultTabStop goes before the first element that the
// schema puts later.
func replaceSetting(root markup.Node, local, fragment string) error {
	if old := root.Child(nsW, local); !old.IsZero() {
		_, err := old.ReplaceXML(fragment)
		return err
	}
	if local == "evenAndOddHeaders" {
		for c := range root.Elements() {
			switch wName(c) {
			case "bookFoldRevPrinting", "bookFoldPrinting", "bookFoldPrintingSheets", "drawingGridHorizontalSpacing",
				"drawingGridVerticalSpacing", "displayHorizontalDrawingGridEvery", "displayVerticalDrawingGridEvery",
				"doNotUseMarginsForDrawingGridOrigin", "drawingGridHorizontalOrigin", "drawingGridVerticalOrigin",
				"doNotShadeFormData", "noPunctuationKerning", "characterSpacingControl", "printTwoOnOne",
				"strictFirstAndLastChars", "noLineBreaksAfter", "noLineBreaksBefore", "savePreviewPicture",
				"doNotValidateAgainstSchema", "saveInvalidXml", "ignoreMixedContent", "alwaysShowPlaceholderText",
				"doNotDemarcateInvalidXml", "saveXmlDataOnly", "useXSLTWhenSaving", "saveThroughXslt", "showXMLTags",
				"alwaysMergeEmptyNamespace", "updateFields", "hdrShapeDefaults", "footnotePr", "endnotePr", "compat",
				"docVars", "rsids", "mathPr", "attachedSchema", "themeFontLang", "clrSchemeMapping",
				"doNotIncludeSubdocsInStats", "doNotAutoCompressPictures", "forceUpgrade", "captions",
				"readModeInkLockDown", "smartTagType", "schemaLibrary", "shapeDefaults", "doNotEmbedSmartTags",
				"decimalSymbol", "listSeparator":
				_, err := c.InsertXMLBefore(fragment)
				return err
			}
		}
		_, err := root.AppendXML(fragment)
		return err
	}
	_, err := insertOrdered(root, settingsOrder, local, fragment)
	return err
}

// DefaultTabStop returns the distance between the tab stops a paragraph has
// where it sets none; 720 twips unless the settings say otherwise.
func (d *Document) DefaultTabStop() Twips {
	s := d.secondary("settings", "settings")
	if v, ok := twipsAttr(child(s, "defaultTabStop"), "val").Get(); ok && v > 0 {
		return v
	}
	return 720
}
