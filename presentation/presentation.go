package presentation

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

type config struct {
	lim     diag.Limits
	size    drawing.Size
	defects []diag.Defect
}

// Option configures [Open] and [New].
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits; the default is the zero [diag.Limits].
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithSlideSize sets the slide size of a presentation made by [New]; the default
// is 12192000 by 6858000, the 16:9 slide of PowerPoint. Each side is kept
// within the bounds PowerPoint accepts, 1 to 56 inches (ECMA-376 Part 1,
// 19.2.1.36). It has no effect on [Open].
func WithSlideSize(width, height drawing.EMU) Option {
	return option(func(c *config) {
		c.size = drawing.Size{CX: min(max(width, 914400), 51206400), CY: min(max(height, 914400), 51206400)}
	})
}

func newConfig(opts []Option) config {
	c := config{size: drawing.Size{CX: 12192000, CY: 6858000}}
	for _, o := range opts {
		o.apply(&c)
	}
	c.lim = c.lim.WithDefaults()
	return c
}

// Presentation is an open presentation.
type Presentation struct {
	pkg  *opc.Package
	lim  diag.Limits
	log  *diag.Log
	main *opc.Part

	mu       sync.Mutex // guards the fields below
	docs     map[*opc.Part]*parsed
	surfaces map[*opc.Part]*surface
	slides   []*Slide // nil until listed
	slideOf  map[*opc.Part]*Slide
	reported map[diag.Defect]bool
	props    *docprops.Properties
	origin   any // kept for the package of another format that read the presentation
}

type parsed struct {
	doc *markup.Document
	err error
}

// Open reads a presentation of the given size. r is read as parts are asked for
// and must stay usable while the Presentation is. It stays the caller's: the
// Presentation never closes it. The content, not a file name, decides what it
// is.
//
// The presentation part is read at once; slides, layouts, masters and the other
// parts are read when first used. Input that is not a presentation is an error
// matching [diag.ErrFormat].
func Open(r io.ReaderAt, size int64, opts ...Option) (*Presentation, error) {
	c := newConfig(opts)
	pkg, err := opc.Open(r, size, opc.WithLimits(c.lim))
	if err != nil {
		return nil, err
	}
	return load(pkg, c)
}

// OpenBytes is [Open] for a presentation held in memory, which must not be
// changed while the Presentation is in use.
func OpenBytes(b []byte, opts ...Option) (*Presentation, error) {
	return Open(bytes.NewReader(b), int64(len(b)), opts...)
}

// OpenFile is [Open] for a file, which the Presentation holds open until
// [Presentation.Close] closes it.
func OpenFile(path string, opts ...Option) (*Presentation, error) {
	c := newConfig(opts)
	pkg, err := opc.OpenFile(path, opc.WithLimits(c.lim))
	if err != nil {
		return nil, err
	}
	p, err := load(pkg, c)
	if err != nil {
		pkg.Close()
	}
	return p, err
}

func wrap(pkg *opc.Package, c config) *Presentation {
	return &Presentation{
		pkg: pkg, lim: c.lim, log: diag.NewLog(c.lim.MaxDefects),
		docs: map[*opc.Part]*parsed{}, surfaces: map[*opc.Part]*surface{},
		slideOf: map[*opc.Part]*Slide{}, reported: map[diag.Defect]bool{},
	}
}

func load(pkg *opc.Package, c config) (*Presentation, error) {
	p := wrap(pkg, c)
	p.main = pkg.MainPart()
	if p.main == nil {
		return nil, diag.NewError(diag.ErrFormat, "pptx.no-main-part", diag.Location{}, "the package has no presentation part")
	}
	d, err := p.xml(p.main)
	if err != nil {
		return nil, err
	}
	if !d.Root().Is(nsP, "presentation") {
		return nil, diag.NewError(diag.ErrFormat, "pptx.wrong-root", diag.Location{Part: p.main.Name()}, "the main part is not a presentation")
	}
	return p, nil
}

// xml returns the parsed markup of a part, parsing it on first use.
func (p *Presentation) xml(part *opc.Part) (*markup.Document, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if c := p.docs[part]; c != nil {
		return c.doc, c.err
	}
	c := &parsed{}
	c.doc, c.err = p.parse(part)
	p.docs[part] = c
	return c.doc, c.err
}

func (p *Presentation) parse(part *opc.Part) (*markup.Document, error) {
	data, err := part.Data()
	if err != nil {
		return nil, err
	}
	return markup.Parse(data, markup.WithLimits(p.lim), markup.WithPart(part.Name()))
}

// root returns the document element of a part, which must have the given name.
// A part that cannot be used is reported as a defect and reads as empty.
func (p *Presentation) root(part *opc.Part, ns, local string) (markup.Node, error) {
	if part == nil {
		return markup.Node{}, nil
	}
	d, err := p.xml(part)
	if err != nil {
		loc := diag.Location{Part: part.Name()}
		var de *diag.Error
		if errors.As(err, &de) {
			loc = de.Defect.Location
		}
		p.report("pptx.part-unreadable", diag.Dropped, loc, "the part cannot be read: "+err.Error())
		return markup.Node{}, err
	}
	if r := d.Root(); r.Is(ns, local) {
		return r, nil
	}
	msg := "the part is not a " + local + " part"
	p.report("pptx.wrong-root", diag.Dropped, diag.Location{Part: part.Name()}, msg)
	return markup.Node{}, diag.NewError(diag.ErrFormat, "pptx.wrong-root", diag.Location{Part: part.Name()}, msg)
}

// report records a defect once.
func (p *Presentation) report(code string, sev diag.Severity, loc diag.Location, msg string) {
	d := diag.Defect{Code: code, Severity: sev, Message: msg, Location: loc}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.reported[d] && len(p.reported) < p.lim.MaxDefects {
		p.reported[d] = true
		p.log.Add(d)
	}
}

// Defects returns what was repaired or dropped while reading, so far: parts are
// checked when they are first used.
func (p *Presentation) Defects() []diag.Defect {
	return append(p.pkg.Defects(), p.log.Defects()...)
}

// Package returns the package underneath. A change made through it to a part the
// presentation has already read is not seen, and is lost if the same part is
// also edited through the presentation.
func (p *Presentation) Package() *opc.Package { return p.pkg }

// Node returns the root element of the presentation part.
func (p *Presentation) Node() markup.Node {
	r, _ := p.root(p.main, nsP, "presentation")
	return r
}

// Properties returns the core, extended and custom properties of the document,
// reading them on first use. Changes to them are written with the presentation.
func (p *Presentation) Properties() (*docprops.Properties, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.props == nil {
		props, err := docprops.Open(p.pkg, docprops.WithLimits(p.lim))
		if err != nil {
			return nil, err
		}
		p.props = props
	}
	return p.props, nil
}

// Close closes the file opened by [OpenFile]; parts not yet read become
// unreadable. It does nothing to a reader given to [Open].
func (p *Presentation) Close() error { return p.pkg.Close() }

// flush hands the edited trees to the package.
func (p *Presentation) flush() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for part, c := range p.docs {
		if c.doc != nil && c.doc.Modified() {
			part.SetData(c.doc.Bytes())
		}
	}
}

// WriteTo writes the presentation in the form it was read from, zip or Flat
// OPC. Parts that were not edited are written as they were, and the same input
// and edits always give the same bytes. w stays open.
func (p *Presentation) WriteTo(w io.Writer) (int64, error) {
	p.flush()
	return p.pkg.WriteTo(w)
}

// WriteToContext is [Presentation.WriteTo], abandoned between parts when ctx is
// done, with the error of ctx. What w has been given by then is incomplete, and
// w stays open.
func (p *Presentation) WriteToContext(ctx context.Context, w io.Writer) (int64, error) {
	p.flush()
	return p.pkg.WriteToContext(ctx, w)
}

// SaveFile writes the presentation to a file, by way of a temporary file beside
// it, so a failure leaves an existing file as it was. path may be the file the
// presentation was opened from. The kind of presentation is not taken from the
// name; see [Presentation.SetFormat].
func (p *Presentation) SaveFile(path string) error {
	p.flush()
	return p.pkg.SaveFile(path)
}

// SaveFileContext is [Presentation.SaveFile], abandoned when ctx is done, with
// the error of ctx; a file that was at path is then as it was.
func (p *Presentation) SaveFileContext(ctx context.Context, path string) error {
	p.flush()
	return p.pkg.SaveFileContext(ctx, path)
}

var mainTypes = []struct {
	f  format.Format
	ct string
}{
	{format.PPTX, ctPML + "presentation.main+xml"},
	{format.PPTM, "application/vnd.ms-powerpoint.presentation.macroEnabled.main+xml"},
	{format.POTX, ctPML + "template.main+xml"},
	{format.POTM, "application/vnd.ms-powerpoint.template.macroEnabled.main+xml"},
	{format.PPSX, ctPML + "slideshow.main+xml"},
	{format.PPSM, "application/vnd.ms-powerpoint.slideshow.macroEnabled.main+xml"},
	{format.PPAM, "application/vnd.ms-powerpoint.addin.macroEnabled.main+xml"},
}

// Format returns the kind of presentation the content type of the main part
// declares, or [format.Unknown].
func (p *Presentation) Format() format.Format {
	for _, t := range mainTypes {
		if t.ct == p.main.ContentType() {
			return t.f
		}
	}
	return format.Unknown
}

// SetFormat turns the presentation into another kind: PPTX, PPTM, POTX, POTM,
// PPSX, PPSM or PPAM. A presentation that holds a macro project cannot become a
// kind without macros; remove the project through [Presentation.Package] first.
func (p *Presentation) SetFormat(f format.Format) error {
	if f == format.PPTX || f == format.POTX || f == format.PPSX {
		rels, err := p.main.Relationships()
		if err != nil {
			return err
		}
		if _, ok := rels.First(relVBA); ok {
			return p.invalid("pptx.has-macros", "the presentation holds a macro project")
		}
	}
	for _, t := range mainTypes {
		if t.f == f {
			return p.main.SetContentType(t.ct)
		}
	}
	return p.invalid("pptx.unsupported-format", "not a presentation format: "+f.String())
}

func (p *Presentation) invalid(code, msg string) error {
	return diag.NewError(diag.ErrInvalid, code, diag.Location{}, msg)
}

// SlideSize returns the size of the slides, zero if the presentation does not
// say.
func (p *Presentation) SlideSize() drawing.Size { return sizeOf(p.Node().Child(nsP, "sldSz")) }

// NotesSize returns the size of the notes pages.
func (p *Presentation) NotesSize() drawing.Size { return sizeOf(p.Node().Child(nsP, "notesSz")) }

func sizeOf(n markup.Node) drawing.Size {
	return drawing.Size{CX: drawing.EMU(intAttr(n, "cx", 0)), CY: drawing.EMU(intAttr(n, "cy", 0))}
}

// DefaultTextStyle returns p:defaultTextStyle, the last list style every text
// inherits from.
func (p *Presentation) DefaultTextStyle() markup.Node {
	return p.Node().Child(nsP, "defaultTextStyle")
}
