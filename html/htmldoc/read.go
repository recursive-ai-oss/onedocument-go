package htmldoc

import (
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/flowdocx"
	"recursiveai.org/go/onedocument/internal/htmlread"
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

// Read reads an HTML page or fragment. The encoding is that of the byte order
// mark or a meta element; a page that declares none is read as UTF-8 if it is
// valid UTF-8. Scripts, event handlers, forms, frames, media, SVG, MathML,
// hidden content, linked style sheets and links that may not be followed are
// left out and reported. A page beyond the limits is an error matching
// diag.ErrLimit.
func Read(data []byte, opts ...Option) (*File, error) {
	return read(data, false, opts)
}

// ReadString is [Read] for a page held as text: its bytes are UTF-8 whatever
// it declares.
func ReadString(page string, opts ...Option) (*File, error) {
	return read([]byte(page), true, opts)
}

func read(data []byte, utf8 bool, opts []Option) (*File, error) {
	o := htmlread.Options{UTF8: utf8}
	for _, opt := range opts {
		opt.apply(&o)
	}
	res, err := htmlread.Read(data, o)
	if err != nil {
		return nil, err
	}
	d, err := flowdocx.Build(res.Document, o.Limits)
	if err != nil {
		return nil, err
	}
	return &File{Document: d, Loss: &res.Loss, Defects: res.Defects}, nil
}
