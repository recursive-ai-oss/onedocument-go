// Package odt converts OpenDocument text documents (ODT, OTT and flat FODT)
// into the word-processing model of package document, and writes that model as
// OpenDocument.
//
// Both directions are conversions between two formats, so each returns a
// [Report] of what did not map. To change an OpenDocument file without losing
// anything, edit its XML through package odf instead.
package odt

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/odf"
)

// Report says what a conversion did.
type Report struct {
	// Format is the OpenDocument format read or written: format.ODT,
	// format.OTT or format.FODT.
	Format format.Format
	// Losses lists what the other format could not carry, or carries only
	// approximately. It is empty when nothing was lost.
	Losses []diag.Loss
	// Defects lists what had to be repaired while reading.
	Defects []diag.Defect
}

// Option configures a conversion.
type Option interface{ apply(*config) }

type config struct {
	lim      diag.Limits
	password string
	format   format.Format
}

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits. A zero field keeps its default.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithPassword gives the password of an encrypted document that is read.
func WithPassword(p string) Option { return option(func(c *config) { c.password = p }) }

// WithFormat chooses what [Write] writes: format.ODT, which is the default,
// format.OTT or format.FODT.
func WithFormat(f format.Format) Option { return option(func(c *config) { c.format = f }) }

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	c.lim = c.lim.WithDefaults()
	return c
}

func (c config) open() []odf.Option {
	return []odf.Option{odf.WithLimits(c.lim), odf.WithPassword(c.password)}
}

// Read converts a text document of the given size. The document it returns is
// held in the word-processing model and does not depend on r.
//
// White space collapses as OpenDocument 1.3 Part 3, 6.1.2 says, except that a
// space ending a paragraph is kept when LibreOffice or a relative of it wrote
// the file, which means it.
//
// An encrypted document needs [WithPassword] and otherwise fails with
// [diag.ErrPassword].
func Read(r io.ReaderAt, size int64, opts ...Option) (*document.Document, *Report, error) {
	c := newConfig(opts)
	p, err := odf.Open(r, size, c.open()...)
	if err != nil {
		return nil, nil, err
	}
	return convert(p, c)
}

// ReadBytes is [Read] of a document held in memory.
func ReadBytes(b []byte, opts ...Option) (*document.Document, *Report, error) {
	return Read(bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadFile is [Read] of a file.
func ReadFile(path string, opts ...Option) (*document.Document, *Report, error) {
	c := newConfig(opts)
	p, err := odf.OpenFile(path, c.open()...)
	if err != nil {
		return nil, nil, err
	}
	defer p.Close()
	return convert(p, c)
}

// Convert is [Read] of a package that is already open.
func Convert(p *odf.Package, opts ...Option) (*document.Document, *Report, error) {
	return convert(p, newConfig(opts))
}

// Write writes a document as OpenDocument, in the format [WithFormat] chooses.
// The same document gives the same bytes.
func Write(w io.Writer, d *document.Document, opts ...Option) (*Report, error) {
	c := newConfig(opts)
	p, rep, err := export(d, c)
	if err != nil {
		return nil, err
	}
	if rep.Format == format.FODT {
		_, err = p.WriteFlatTo(w)
	} else {
		_, err = p.WriteTo(w)
	}
	return rep, err
}

// WriteFile writes a document to a file in the format of its extension, .odt,
// .ott or .fodt, through a temporary file which then takes its place.
func WriteFile(path string, d *document.Document, opts ...Option) (*Report, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".odt":
		opts = append(opts, WithFormat(format.ODT))
	case ".ott":
		opts = append(opts, WithFormat(format.OTT))
	case ".fodt":
		opts = append(opts, WithFormat(format.FODT))
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".odt-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	rep, err := Write(f, d, opts...)
	if e := f.Chmod(0o644); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return nil, err
	}
	return rep, os.Rename(f.Name(), path)
}

// Export converts a document into an OpenDocument package, which the caller
// may add to before saving it. With [WithFormat] of format.FODT, save it with
// [odf.Package.WriteFlatTo].
func Export(d *document.Document, opts ...Option) (*odf.Package, *Report, error) {
	return export(d, newConfig(opts))
}
