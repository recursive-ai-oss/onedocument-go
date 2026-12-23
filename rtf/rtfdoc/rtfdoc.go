// Package rtfdoc reads RTF into a word-processing document and writes a
// document as RTF. Both directions return a report of what could not be
// carried over.
//
//	doc, lost, err := rtfdoc.ReadFile("in.rtf")
//	if err != nil {
//		return err
//	}
//	fmt.Println(lost.Losses())
//	if _, err := rtfdoc.WriteFile("out.rtf", doc); err != nil {
//		return err
//	}
//
// [Parse] gives a [File]: the document, ready for everything the document
// package does, together with the bytes it was read from. Writing the File
// back without having changed the document gives those bytes again. After a
// change, and for any other document, [Write] writes new RTF.
package rtfdoc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/internal/rtfread"
	"recursiveai.org/go/onedocument/internal/source"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/internal/unseal"
	"recursiveai.org/go/onedocument/officecrypt"
)

type config struct {
	lim  diag.Limits
	stop *stop.Check // of a read under a context
}

// Option configures reading.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits for the input and the document; the
// default is the zero [diag.Limits].
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// File is an RTF file read as a document. It is not safe for concurrent use
// while the document is being changed.
type File struct {
	// Document holds the content. It is a WordprocessingML document in
	// memory, and can be saved as DOCX.
	Document *document.Document
	// Loss lists what of the file the document does not hold.
	Loss *diag.LossReport
	// Defects lists what was wrong with the file.
	Defects []diag.Defect

	source []byte
	before [sha256.Size]byte // of the document as it was read
}

// Read reads RTF of the given size in r into a document; what it left out is
// in the report and in the document's Defects. [Parse] keeps the file beside
// the document.
func Read(r io.ReaderAt, size int64, opts ...Option) (*document.Document, *diag.LossReport, error) {
	return ReadContext(context.Background(), r, size, opts...)
}

// ReadContext is [Read] that ends with the error of ctx once ctx is done. What
// it returns does not depend on ctx.
func ReadContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (*document.Document, *diag.LossReport, error) {
	c := newConfig(opts)
	c.stop = stop.New(ctx)
	if err := c.stop.Err(); err != nil {
		return nil, nil, err
	}
	data, err := source.ReadAll(r, size, c.lim.WithDefaults().MaxPartSize)
	if err != nil {
		return nil, nil, err
	}
	f, err := parse(data, c)
	if err != nil {
		return stop.Result[*document.Document](c.stop, nil, nil, err)
	}
	bridge.AddDocumentDefects(f.Document, f.Defects)
	return stop.Result(c.stop, f.Document, f.Loss, nil)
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
	b, err := source.File(path, newConfig(opts).lim.WithDefaults().MaxPartSize)
	if err != nil {
		return nil, nil, err
	}
	return ReadContext(ctx, bytes.NewReader(b), int64(len(b)), opts...)
}

// Parse reads RTF. Input that is not RTF fails with an error matching
// [diag.ErrFormat] and input over a limit with one matching [diag.ErrLimit];
// other damage is read as far as it can be and listed in [File.Defects].
// data is kept and must not be changed while the File is in use.
func Parse(data []byte, opts ...Option) (*File, error) {
	return ParseContext(context.Background(), data, opts...)
}

// ParseContext is [Parse] that ends with the error of ctx once ctx is done.
func ParseContext(ctx context.Context, data []byte, opts ...Option) (*File, error) {
	c := newConfig(opts)
	c.stop = stop.New(ctx)
	if err := c.stop.Err(); err != nil {
		return nil, err
	}
	f, err := parse(data, c)
	if e := c.stop.Err(); e != nil {
		return nil, e
	}
	return f, err
}

func parse(data []byte, c config) (*File, error) {
	m, err := rtfread.Read(data, rtfread.Options{Limits: c.lim, Stop: c.stop})
	if err != nil {
		return nil, err
	}
	d, err := build(m, c.lim, c.stop)
	if err != nil {
		return nil, err
	}
	f := &File{Document: d, Loss: m.Losses, Defects: m.Defects, source: data}
	if f.before, err = digest(d); err != nil {
		return nil, err
	}
	return f, nil
}

func digest(d *document.Document) (sum [sha256.Size]byte, err error) {
	h := sha256.New()
	if _, err = d.WriteZipTo(h, officecrypt.WithoutEncryption()); err != nil {
		return sum, err
	}
	h.Sum(sum[:0])
	return sum, nil
}

// Write writes the file as RTF: the bytes it was read from while the document
// is unchanged, and otherwise what [Write] makes of the document, with its
// loss report.
func (f *File) Write(w io.Writer) (*diag.LossReport, error) {
	return f.WriteContext(context.Background(), w)
}

// WriteContext is [File.Write], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func (f *File) WriteContext(ctx context.Context, w io.Writer) (*diag.LossReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := unseal.Refuse(f.Document.Encryption(), "RTF"); err != nil {
		return nil, err
	}
	sum, err := digest(f.Document)
	if err != nil {
		return nil, err
	}
	if sum == f.before {
		_, err = io.Copy(w, bytes.NewReader(f.source))
		return &diag.LossReport{}, err
	}
	return WriteContext(ctx, w, f.Document)
}

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	return c
}
