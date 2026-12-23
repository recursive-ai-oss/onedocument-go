// Package odt converts OpenDocument text documents (ODT, OTT and flat FODT)
// into the word-processing model of package document, and writes that model as
// OpenDocument.
//
// Both directions are conversions between two formats, so each returns a
// report of what did not map; it is empty when nothing was lost. To change an
// OpenDocument file without losing anything, edit its XML through package odf
// instead.
package odt

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"recursiveai.org/go/onedocument/officecrypt"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/odf"
)

// Option configures a conversion.
type Option interface{ apply(*config) }

type config struct {
	lim         diag.Limits
	password    string
	passwordSet bool // WithPassword was given, if only to say none
	encryption  []officecrypt.Option
	format      format.Format
}

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits. A zero field keeps its default.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithPassword gives the password of an encrypted document that is read. To
// [Write], [WriteFile] and [Export] it gives the password to encrypt with, in
// place of the one the model was read with; an empty one writes unencrypted.
// Without this option what was read from an encrypted file is encrypted again.
// A flat document cannot be encrypted.
func WithPassword(p string) Option {
	return option(func(c *config) { c.password, c.passwordSet = p, true })
}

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
// What had to be repaired is in the document's Defects, and what the model
// cannot hold is in the report. The format of the file shows in the document's:
// format.DOTX for a template, else format.DOCX.
//
// White space collapses as OpenDocument 1.3 Part 3, 6.1.2 says, except that a
// space ending a paragraph is kept when LibreOffice or a relative of it wrote
// the file, which means it.
//
// An encrypted document needs [WithPassword] and otherwise fails with
// [diag.ErrPassword].
func Read(r io.ReaderAt, size int64, opts ...Option) (*document.Document, *diag.LossReport, error) {
	c := newConfig(opts)
	p, err := odf.Open(r, size, c.open()...)
	if err != nil {
		return nil, nil, err
	}
	return convert(p, c)
}

// ReadBytes is [Read] of a document held in memory.
func ReadBytes(b []byte, opts ...Option) (*document.Document, *diag.LossReport, error) {
	return Read(bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadFile is [Read] of a file.
func ReadFile(path string, opts ...Option) (*document.Document, *diag.LossReport, error) {
	c := newConfig(opts)
	p, err := odf.OpenFile(path, c.open()...)
	if err != nil {
		return nil, nil, err
	}
	defer p.Close()
	return convert(p, c)
}

// Convert is [Read] of a package that is already open.
func Convert(p *odf.Package, opts ...Option) (*document.Document, *diag.LossReport, error) {
	return convert(p, newConfig(opts))
}

// Write writes a document as OpenDocument, in the format [WithFormat] chooses.
// The same document gives the same bytes, unless a password is given: salts
// are random.
func Write(w io.Writer, d *document.Document, opts ...Option) (*diag.LossReport, error) {
	c := newConfig(opts)
	p, rep, err := export(d, c)
	if err != nil {
		return nil, err
	}
	if c.format == format.FODT {
		_, err = p.WriteFlatTo(w)
	} else {
		_, err = p.WriteTo(w)
	}
	return rep, err
}

// WriteFile writes a document to a file in the format of its extension, .odt,
// .ott or .fodt, through a temporary file which then takes its place.
func WriteFile(path string, d *document.Document, opts ...Option) (*diag.LossReport, error) {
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
func Export(d *document.Document, opts ...Option) (*odf.Package, *diag.LossReport, error) {
	return export(d, newConfig(opts))
}

// protect takes the password of a protected model unless one was given.
func (c *config) protect(p *officecrypt.Protection) error {
	if c.passwordSet || p == nil {
		return nil
	}
	if p.Password() == "" {
		return diag.NewError(diag.ErrInvalid, "odt.empty-password", diag.Location{}, "the password is empty")
	}
	c.password, c.encryption = p.Password(), p.Options()
	return nil
}
