// Package wordml reads Word 2003 XML (WordprocessingML 2003) and converts it
// to a [document.Document]. The format is read only.
//
// [Read] and [ReadBytes] convert in one call. [Parse] keeps the file as it
// was, as a tree of package markup, for what the conversion does not carry.
//
// The converted document keeps styles, numbering, sections, headers and
// footers, tables, notes, comments, bookmarks, links, fields, tracked changes
// with their deleted text, pictures, text boxes and properties. The text
// inside smart tags and elements of custom schemas is kept and the elements
// are not. What is not carried over is named in the loss report under one of
// these codes: background, compatibility, customXml, formattingRevisions,
// links, objects, pictures, properties, settings, smartTags, unmapped, vba.
//
// Values that the format does not allow are repaired or left out, each with a
// [diag.Defect] that gives its offset in the file.
package wordml

import (
	"io"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/xml2003/internal/common"
)

// Namespaces of the format.
const (
	// Namespace is the namespace of the root element, w:wordDocument.
	Namespace = "http://schemas.microsoft.com/office/word/2003/wordml"
	nsAux     = "http://schemas.microsoft.com/office/word/2003/auxHint"
	nsAML     = "http://schemas.microsoft.com/aml/2001/core"
	nsVML     = "urn:schemas-microsoft-com:vml"
	nsVWord   = "urn:schemas-microsoft-com:office:word"
)

type config struct {
	lim diag.Limits
	log *diag.Log
}

// Option configures reading.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits bounds what reading may consume. The default is the zero
// [diag.Limits], which takes every default.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithDefects adds the defects met while converting to log. Without it they
// are available only from [File.Defects].
func WithDefects(log *diag.Log) Option { return option(func(c *config) { c.log = log }) }

// File is a parsed Word 2003 XML file. It may be used by several goroutines
// at once, except for [File.Document] and [File.Defects].
type File struct {
	data    []byte
	tree    *markup.Document
	cfg     config
	defects []diag.Defect
}

// Parse reads the XML of a file and checks that it is a WordprocessingML 2003
// document. It retains data. The error matches [diag.ErrFormat] for input that
// is not well formed or has another root element, and [diag.ErrLimit] for
// input past a limit. A document type declaration is refused.
func Parse(data []byte, opts ...Option) (*File, error) {
	var cfg config
	for _, o := range opts {
		o.apply(&cfg)
	}
	tree, err := common.Parse(data, Namespace, "wordDocument", cfg.lim)
	if err != nil {
		return nil, err
	}
	return &File{data: data, tree: tree, cfg: cfg}, nil
}

// Bytes returns the file as it was read.
func (f *File) Bytes() []byte { return f.data }

// Root returns the w:wordDocument element. Changing the tree changes what
// [File.Document] converts and not what [File.Bytes] returns.
func (f *File) Root() markup.Node { return f.tree.Root() }

// Defects returns what was repaired or left out by the last call of
// [File.Document].
func (f *File) Defects() []diag.Defect { return append([]diag.Defect(nil), f.defects...) }

// Document converts the file. Each call makes a new document and a new report
// of what it could not carry. The document is a DOCX: saving it writes one.
func (f *File) Document() (*document.Document, *diag.LossReport, error) {
	c := common.NewConversion(f.cfg.lim)
	out, err := convert(c, f.tree.Root())
	f.defects = c.Log.Defects()
	for _, d := range f.defects {
		f.cfg.log.Add(d)
	}
	if err != nil {
		return nil, nil, err
	}
	d, err := document.OpenBytes(out, document.WithLimits(common.Reopen(f.cfg.lim)))
	if err != nil {
		return nil, nil, err
	}
	return d, &c.Loss, nil
}

// ReadBytes converts a Word 2003 XML file.
func ReadBytes(b []byte, opts ...Option) (*document.Document, *diag.LossReport, error) {
	f, err := Parse(b, opts...)
	if err != nil {
		return nil, nil, err
	}
	return f.Document()
}

// Read converts a Word 2003 XML file of the given size.
func Read(r io.ReaderAt, size int64, opts ...Option) (*document.Document, *diag.LossReport, error) {
	var cfg config
	for _, o := range opts {
		o.apply(&cfg)
	}
	b, err := common.ReadAll(r, size, cfg.lim)
	if err != nil {
		return nil, nil, err
	}
	return ReadBytes(b, opts...)
}
