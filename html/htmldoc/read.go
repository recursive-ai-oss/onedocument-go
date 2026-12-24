package htmldoc

import (
	"bytes"
	"context"
	"io"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/internal/flowdocx"
	"recursiveai.org/go/onedocument/internal/htmlread"
	"recursiveai.org/go/onedocument/internal/source"
	"recursiveai.org/go/onedocument/internal/stop"
)

// Option changes how a page is read.
type Option interface{ apply(*htmlread.Options) }

type option func(*htmlread.Options)

func (o option) apply(c *htmlread.Options) { o(c) }

// WithImageResolver gives the bytes of the pictures a page links to. resolve
// is handed each img source that is not a data: address, as written; it
// returns false for one it does not give. Without it no linked picture is
// read: nothing is ever opened or fetched by this package.
func WithImageResolver(resolve func(address string) ([]byte, bool)) Option {
	return option(func(o *htmlread.Options) { o.Resolve = resolve })
}

// KeepInert also keeps the text of form controls and of the fallbacks of
// frames, objects and media, and links with schemes other than the usual ones.
// Scripts, event handlers and javascript:, vbscript:, data: and blob: targets
// are left out all the same, and local ones unless [KeepLocalLinks] is given.
func KeepInert() Option { return option(func(o *htmlread.Options) { o.KeepInert = true }) }

// KeepLocalLinks keeps links to files of this computer or of another one:
// file: addresses, drive paths, network paths such as \\host\share or //host
// and paths that begin with a backslash. Without it they are left out, because
// following one can open a file or send the reader's credentials to a server.
func KeepLocalLinks() Option { return option(func(o *htmlread.Options) { o.LocalLinks = true }) }

// WithLanguage names the language of a page that declares none, such as
// "en-GB".
func WithLanguage(tag string) Option {
	return option(func(o *htmlread.Options) { o.Language = tag })
}

// WithLimits bounds what reading may use. MaxPartSize bounds the page and its
// pictures, MaxXMLDepth the nesting of elements and MaxXMLAttributes the
// attributes of one tag.
func WithLimits(l diag.Limits) Option { return option(func(o *htmlread.Options) { o.Limits = l }) }

// File is a page read.
type File struct {
	// Document is what the page says.
	Document *document.Document
	// Loss lists what was left out or approximated, and Defects each element
	// left out, with its place in the page.
	Loss    *diag.LossReport
	Defects []diag.Defect
}

// Read reads an HTML page of the given size in r into a document; what it left out is
// in the report and in the document's Defects. [Parse] keeps the file beside
// the document.
func Read(r io.ReaderAt, size int64, opts ...Option) (*document.Document, *diag.LossReport, error) {
	return ReadContext(context.Background(), r, size, opts...)
}

// ReadContext is [Read] that ends with the error of ctx once ctx is done. What
// it returns does not depend on ctx.
func ReadContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (*document.Document, *diag.LossReport, error) {
	c := newConfig(opts)
	c.Stop = stop.New(ctx)
	if err := c.Stop.Err(); err != nil {
		return nil, nil, err
	}
	data, err := source.ReadAll(r, size, c.Limits.WithDefaults().MaxPartSize)
	if err != nil {
		return nil, nil, err
	}
	f, err := parse(data, false, c)
	if err != nil {
		return stop.Result[*document.Document](c.Stop, nil, nil, err)
	}
	bridge.AddDocumentDefects(f.Document, f.Defects)
	return stop.Result(c.Stop, f.Document, f.Loss, nil)
}

// ReadBytes is [Read] of a file held in memory.
func ReadBytes(b []byte, opts ...Option) (*document.Document, *diag.LossReport, error) {
	return ReadContext(context.Background(), bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadBytesContext is [ReadBytes] under a context, as [ReadContext].
func ReadBytesContext(ctx context.Context, b []byte, opts ...Option) (*document.Document, *diag.LossReport, error) {
	return ReadContext(ctx, bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadFile is [Read] of the file at path.
func ReadFile(path string, opts ...Option) (*document.Document, *diag.LossReport, error) {
	return ReadFileContext(context.Background(), path, opts...)
}

// ReadFileContext is [ReadFile] under a context, as [ReadContext].
func ReadFileContext(ctx context.Context, path string, opts ...Option) (*document.Document, *diag.LossReport, error) {
	b, err := source.File(path, newConfig(opts).Limits.WithDefaults().MaxPartSize)
	if err != nil {
		return nil, nil, err
	}
	return ReadContext(ctx, bytes.NewReader(b), int64(len(b)), opts...)
}

// Parse reads an HTML page or fragment. The encoding is that of the byte order
// mark or a meta element; a page that declares none is read as UTF-8 if it is
// valid UTF-8. Scripts, event handlers, forms, frames, media, SVG, MathML,
// hidden content, linked style sheets and links that may not be followed are
// left out and reported. A page beyond the limits is an error matching
// diag.ErrLimit.
func Parse(data []byte, opts ...Option) (*File, error) {
	return ParseContext(context.Background(), data, opts...)
}

// ParseContext is [Parse] that ends with the error of ctx once ctx is done.
func ParseContext(ctx context.Context, data []byte, opts ...Option) (*File, error) {
	return parseContext(ctx, data, false, opts)
}

// ParseString is [Parse] for a page held as text: its bytes are UTF-8 whatever
// it declares.
func ParseString(page string, opts ...Option) (*File, error) {
	return parseContext(context.Background(), []byte(page), true, opts)
}

func parseContext(ctx context.Context, data []byte, utf8 bool, opts []Option) (*File, error) {
	c := newConfig(opts)
	c.Stop = stop.New(ctx)
	if err := c.Stop.Err(); err != nil {
		return nil, err
	}
	f, err := parse(data, utf8, c)
	if e := c.Stop.Err(); e != nil {
		return nil, e
	}
	return f, err
}

func parse(data []byte, utf8 bool, o htmlread.Options) (*File, error) {
	o.UTF8 = utf8
	res, err := htmlread.Read(data, o)
	if err != nil {
		return nil, err
	}
	d, err := flowdocx.Build(res.Document, o.Limits, o.Stop, "html", &res.Loss)
	if err != nil {
		return nil, err
	}
	return &File{Document: d, Loss: &res.Loss, Defects: res.Defects}, nil
}

func newConfig(opts []Option) htmlread.Options {
	var o htmlread.Options
	for _, opt := range opts {
		opt.apply(&o)
	}
	return o
}
