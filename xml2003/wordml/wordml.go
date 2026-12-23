// Package wordml reads Word 2003 XML (WordprocessingML 2003) and converts it
// to a [document.Document]. The format is read only.
//
//	doc, lost, err := wordml.ReadFile("old-word.xml")
//	if err != nil {
//		return err
//	}
//	fmt.Println(lost.Losses())
//	if err := doc.SaveFile("word.docx"); err != nil {
//		return err
//	}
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
	"bytes"
	"context"
	"io"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/internal/source"
	"recursiveai.org/go/onedocument/internal/stop"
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
	lim  diag.Limits
	log  *diag.Log
	stop *stop.Check // of a read under a context
}

// Option configures reading.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits bounds what reading may consume. The default is the zero
// [diag.Limits], which takes every default.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithDefectLog adds the defects met while converting to log. Without it they
// are available only from [File.Defects].
func WithDefectLog(log *diag.Log) Option { return option(func(c *config) { c.log = log }) }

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
	c.Stop = f.cfg.stop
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

// Read converts a Word 2003 XML file of the given size. What was repaired or left
// out is in the report and in the Defects of what it returns. [Parse] keeps the
// file beside the conversion.
func Read(r io.ReaderAt, size int64, opts ...Option) (*document.Document, *diag.LossReport, error) {
	return ReadContext(context.Background(), r, size, opts...)
}

// ReadContext is [Read] that ends with the error of ctx once ctx is done. What
// it returns does not depend on ctx.
func ReadContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (*document.Document, *diag.LossReport, error) {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	c.stop = stop.New(ctx)
	if err := c.stop.Err(); err != nil {
		return nil, nil, err
	}
	b, err := common.ReadAll(r, size, c.lim)
	if err != nil {
		return nil, nil, err
	}
	f, err := Parse(b, opts...)
	if err != nil {
		return stop.Result[*document.Document](c.stop, nil, nil, err)
	}
	f.cfg.stop = c.stop
	made, loss, err := f.Document()
	if err == nil {
		bridge.AddDocumentDefects(made, f.defects)
	}
	return stop.Result(c.stop, made, loss, err)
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
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	b, err := source.File(path, c.lim.WithDefaults().MaxPartSize)
	if err != nil {
		return nil, nil, err
	}
	return ReadContext(ctx, bytes.NewReader(b), int64(len(b)), opts...)
}
