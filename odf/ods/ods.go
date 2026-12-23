// Package ods converts OpenDocument spreadsheets (ODS, OTS and flat FODS)
// into the model of package spreadsheet, and writes that model as
// OpenDocument.
//
// Converting both ways; look at both reports.
//
//	m, lost, err := ods.ReadFile("in.ods")
//	if err != nil {
//		return err
//	}
//	fmt.Println(lost.Losses())
//	if _, err := ods.WriteFile("out.ods", m); err != nil {
//		return err
//	}
//
// Both directions are conversions between two formats, so each returns a
// report of what did not map; it is empty when nothing was lost. To change an
// OpenDocument file without losing anything, edit its XML through package odf
// instead. Charts become chart objects, and chart objects charts; what has no
// counterpart is reported, as pivot tables are, which are not converted.
package ods

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"

	"recursiveai.org/go/onedocument/internal/atomicfile"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/internal/origin"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// Option configures a conversion.
type Option interface{ apply(*config) }

type config struct {
	lim         diag.Limits
	password    string
	passwordSet bool // WithPassword was given, if only to say none
	encryption  []officecrypt.Option
	format      format.Format
	stop        *stop.Check // of a read under a context
}

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits. A zero field keeps its default.
// MaxCells bounds the cells a file may describe; of those, at most four
// million may come from repeating one cell or row.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithPassword gives the password of an encrypted document that is read. To
// [Write], [WriteFile] and [Export] it gives the password to encrypt with, in
// place of the one the model was read with; an empty one writes unencrypted.
// Without this option what was read from an encrypted file is encrypted again.
// A flat document cannot be encrypted.
func WithPassword(p string) Option {
	return option(func(c *config) { c.password, c.passwordSet = p, true })
}

// WithFormat chooses what [Write] writes: format.ODS, which is the default,
// format.OTS or format.FODS.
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

// Read converts a spreadsheet document of the given size. The workbook it
// returns is held in the spreadsheet model and does not depend on r.
//
// What had to be repaired is in the workbook's Defects, and what the model
// cannot hold is in the report. The format of the file shows in the
// workbook's: format.XLTX for a template, else format.XLSX. Nothing is
// recalculated: every formula keeps the result the file stores.
//
// An encrypted document needs [WithPassword] and otherwise fails with
// [diag.ErrPassword].
func Read(r io.ReaderAt, size int64, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return ReadContext(context.Background(), r, size, opts...)
}

// ReadContext is [Read] that ends with the error of ctx once ctx is done. What
// it returns does not depend on ctx.
func ReadContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	c := newConfig(opts)
	c.stop = stop.New(ctx)
	if err := c.stop.Err(); err != nil {
		return nil, nil, err
	}
	p, err := odf.Open(r, size, c.open()...)
	if err != nil {
		return stop.Result[*spreadsheet.Workbook](c.stop, nil, nil, err)
	}
	made, loss, err := convert(p, c)
	return stop.Result(c.stop, made, loss, err)
}

// ReadBytes is [Read] of a file held in memory.
func ReadBytes(b []byte, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return ReadContext(context.Background(), bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadBytesContext is [ReadBytes] under a context, as [ReadContext].
func ReadBytesContext(ctx context.Context, b []byte, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return ReadContext(ctx, bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadFile is [Read] of the file at path.
func ReadFile(path string, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return ReadFileContext(context.Background(), path, opts...)
}

// ReadFileContext is [ReadFile] under a context, as [ReadContext].
func ReadFileContext(ctx context.Context, path string, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	c := newConfig(opts)
	c.stop = stop.New(ctx)
	if err := c.stop.Err(); err != nil {
		return nil, nil, err
	}
	p, err := odf.OpenFile(path, c.open()...)
	if err != nil {
		return nil, nil, err
	}
	defer p.Close()
	made, loss, err := convert(p, c)
	return stop.Result(c.stop, made, loss, err)
}

// Convert is [Read] of a package that is already open.
func Convert(p *odf.Package, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return convert(p, newConfig(opts))
}

// ConvertContext is [Convert] that ends with the error of ctx once ctx is done.
func ConvertContext(ctx context.Context, p *odf.Package, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	c := newConfig(opts)
	c.stop = stop.New(ctx)
	if err := c.stop.Err(); err != nil {
		return nil, nil, err
	}
	made, loss, err := convert(p, c)
	return stop.Result(c.stop, made, loss, err)
}

// Write writes a workbook as OpenDocument, in the format [WithFormat] chooses.
// The same workbook gives the same bytes, unless a password is given: salts
// are random.
//
// A workbook read from an OpenDocument file without loss or repair, and not
// changed since, is written as that file when the same format is asked for. A
// changed one is written anew from the workbook, taking over only the user
// interface settings and RDF metadata of the file.
func Write(w io.Writer, wb *spreadsheet.Workbook, opts ...Option) (*diag.LossReport, error) {
	return WriteContext(context.Background(), w, wb, opts...)
}

// WriteContext is [Write], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func WriteContext(ctx context.Context, w io.Writer, wb *spreadsheet.Workbook, opts ...Option) (*diag.LossReport, error) {
	check := stop.New(ctx)
	w = atomicfile.Writer(ctx, w)
	c := newConfig(opts)
	c.stop = check
	p, rep, err := save(wb, c)
	if err != nil {
		return nil, err
	}
	if err := check.Err(); err != nil {
		return nil, err
	}
	if c.format == format.FODS {
		_, err = p.WriteFlatTo(w)
	} else {
		_, err = p.WriteTo(w)
	}
	return rep, err
}

// WriteFile writes a workbook to a file in the format of its extension, .ods,
// .ots or .fods, through a temporary file which then takes its place.
func WriteFile(path string, wb *spreadsheet.Workbook, opts ...Option) (*diag.LossReport, error) {
	return WriteFileContext(context.Background(), path, wb, opts...)
}

// WriteFileContext is [WriteFile], abandoned with the error of ctx when ctx is
// done. An existing file is then left as it was, and no temporary file
// remains.
func WriteFileContext(ctx context.Context, path string, wb *spreadsheet.Workbook, opts ...Option) (*diag.LossReport, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ods":
		opts = append(opts, WithFormat(format.ODS))
	case ".ots":
		opts = append(opts, WithFormat(format.OTS))
	case ".fods":
		opts = append(opts, WithFormat(format.FODS))
	}
	return atomicfile.WriteReportContext(ctx, path, func(w io.Writer) (*diag.LossReport, error) {
		return WriteContext(ctx, w, wb, opts...)
	})
}

// Export converts a workbook into an OpenDocument package, which the caller
// may add to before saving it. With [WithFormat] of format.FODS, save it with
// [odf.Package.WriteFlatTo]. Like [Write], it gives back the file of an
// unchanged workbook.
func Export(wb *spreadsheet.Workbook, opts ...Option) (*odf.Package, *diag.LossReport, error) {
	return save(wb, newConfig(opts))
}

// save exports a workbook and lets the file it was read from have its say.
func save(wb *spreadsheet.Workbook, c config) (*odf.Package, *diag.LossReport, error) {
	if err := c.protect(wb.Encryption()); err != nil {
		return nil, nil, err
	}
	p, rep, err := export(wb, c)
	if err != nil {
		return nil, nil, err
	}
	src, _ := (*bridge.Origin(wb)).(*origin.Source)
	if src == nil || c.password != "" {
		return p, rep, nil
	}
	p, err = src.Apply(p, c.format == format.FODS, rep, c.lim, func(first *odf.Package) (*odf.Package, *diag.LossReport, error) {
		wb, _, err := convert(first, c)
		if err != nil {
			return nil, nil, err
		}
		return export(wb, c)
	})
	if err != nil {
		return nil, nil, err
	}
	return p, rep, nil
}

// protect takes the password of a protected model unless one was given.
func (c *config) protect(p *officecrypt.Protection) error {
	if c.passwordSet || p == nil {
		return nil
	}
	if p.Password() == "" {
		return diag.NewError(diag.ErrInvalid, "ods.empty-password", diag.Location{}, "the password is empty")
	}
	c.password, c.encryption = p.Password(), p.Options()
	return nil
}
