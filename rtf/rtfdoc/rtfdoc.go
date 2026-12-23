// Package rtfdoc reads RTF into a word-processing document and writes a
// document as RTF. Both directions return a report of what could not be
// carried over.
//
// [Read] gives a [File]: the document, ready for everything the document
// package does, together with the bytes it was read from. Writing the File
// back without having changed the document gives those bytes again. After a
// change, and for any other document, [Write] writes new RTF.
package rtfdoc

import (
	"bytes"
	"crypto/sha256"
	"io"
	"recursiveai.org/go/onedocument/internal/unseal"
	"recursiveai.org/go/onedocument/officecrypt"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/rtfread"
)

type config struct{ lim diag.Limits }

// Option configures [Read].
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

// Read reads RTF. Input that is not RTF fails with an error matching
// [diag.ErrFormat] and input over a limit with one matching [diag.ErrLimit];
// other damage is read as far as it can be and listed in [File.Defects].
// data is kept and must not be changed while the File is in use.
func Read(data []byte, opts ...Option) (*File, error) {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	m, err := rtfread.Read(data, rtfread.Options{Limits: c.lim})
	if err != nil {
		return nil, err
	}
	d, err := build(m, c.lim)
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
	return Write(w, f.Document)
}
