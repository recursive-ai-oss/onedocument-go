package onedocument

import (
	"context"
	"io"
	"path/filepath"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/template"
)

func invalid(msg string) error {
	return diag.NewError(diag.ErrInvalid, "format.invalid-call", diag.Location{}, msg)
}

func (f *File) write(ctx context.Context, w io.Writer, to format.Format) (*diag.LossReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	save := codecs[to].save
	if save == nil {
		return nil, unsupported(to, "written")
	}
	report, err := save(ctx, f, w)
	if report.Lossless() {
		report = nil
	}
	return report, err
}

// Write writes the file to w in the given format, which need not be the one it
// was read from. A format of another kind of file, and one that cannot be
// written, give an error matching [diag.ErrUnsupported]. A format without
// macros is refused while the file holds them: nothing is dropped unasked.
//
// Delimited text is written as package csv writes it, with the delimiter it was
// read with when it is written in its own format.
//
// The report lists what the format could not carry over; it is nil when
// nothing was lost. What is written from an encrypted file is not encrypted.
func (f *File) Write(w io.Writer, to format.Format) (*diag.LossReport, error) {
	return f.WriteContext(context.Background(), w, to)
}

// WriteContext is [File.Write], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func (f *File) WriteContext(ctx context.Context, w io.Writer, to format.Format) (*diag.LossReport, error) {
	report, err := f.write(ctx, atomicfile.Writer(ctx, w), to)
	if e := ctx.Err(); e != nil {
		err = e
	}
	return report, err
}

// target is the format a file of this one is saved in under a name.
func (f *File) target(path string, c config) (format.Format, error) {
	ext := strings.ToLower(filepath.Ext(path))
	switch {
	case c.output != format.Unknown:
		return c.output, nil
	case ext == "":
		return f.format, nil
	case ext == ".xml" && f.format.Flat() != format.Unknown:
		return f.format.Flat(), nil
	}
	if to := format.ByExtension(path); to != format.Unknown {
		return to, nil
	}
	return 0, diag.NewError(diag.ErrUnsupported, "unsupported.extension", diag.Location{},
		"no format has the extension "+ext)
}

// SaveFile writes the file to path, in the format of [WithOutputFormat] or else
// the one the extension of path shows; without an extension, the format it was
// read in. ".xml" is the Flat OPC form of an Office Open XML file. It writes
// as [File.Write] does, to a temporary file that is renamed over path, so a
// failure leaves an existing file as it was. path may be the file that was
// opened, except that an encrypted file is not overwritten.
func (f *File) SaveFile(path string, opts ...Option) (*diag.LossReport, error) {
	return f.SaveFileContext(context.Background(), path, opts...)
}

// SaveFileContext is [File.SaveFile], abandoned when ctx is done, with the
// error of ctx; an existing file is then left as it was.
func (f *File) SaveFileContext(ctx context.Context, path string, opts ...Option) (*diag.LossReport, error) {
	c := newConfig(opts)
	to, err := f.target(path, c)
	if err != nil {
		return nil, err
	}
	if c.paint.set {
		// The options of this call hold for this call.
		this := *f
		this.paint = c.paint
		return this.saveAs(ctx, path, to)
	}
	return f.saveAs(ctx, path, to)
}

func (f *File) saveAs(ctx context.Context, path string, to format.Format) (report *diag.LossReport, err error) {
	if f.encrypted && f.source.Same(path) {
		return nil, invalid("saving over an encrypted file would leave it unencrypted")
	}
	err = atomicfile.Write(ctx, path, f.source, func(w io.Writer) error {
		report, err = f.write(ctx, w, to)
		return err
	})
	if err != nil {
		return nil, err
	}
	return report, nil
}

// Save writes the file back to where [Open] read it from, in the format it was
// read in. A file opened from memory or a reader has no such place, and an
// encrypted one is not overwritten; both give an error matching
// [diag.ErrInvalid].
func (f *File) Save() (*diag.LossReport, error) { return f.SaveContext(context.Background()) }

// SaveContext is [File.Save], abandoned when ctx is done.
func (f *File) SaveContext(ctx context.Context) (*diag.LossReport, error) {
	if f.path == "" {
		return nil, invalid("the file was not opened from a path")
	}
	return f.saveAs(ctx, f.path, f.format)
}

// Convert reads the file at in, whatever it holds, and writes it to out as
// [File.SaveFile] does: the format of out is told from its name, or given by
// [WithOutputFormat]. The report lists what was lost; it is nil when nothing
// was.
func Convert(in, out string, opts ...Option) (*diag.LossReport, error) {
	return ConvertContext(context.Background(), in, out, opts...)
}

// ConvertContext is [Convert], abandoned with the error of ctx when ctx is
// done.
func ConvertContext(ctx context.Context, in, out string, opts ...Option) (*diag.LossReport, error) {
	f, err := OpenContext(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	saved, err := f.SaveFileContext(ctx, out, opts...)
	if err != nil || f.losses == nil || f.losses.Lossless() {
		return saved, err
	}
	report := &diag.LossReport{}
	report.Merge(f.losses)
	if saved != nil {
		report.Merge(saved)
	}
	return report, nil
}

// RenderTemplate fills the template at path with data and writes the document
// to out, in the format the name of out or [WithOutputFormat] gives, which must
// be one of the template's family. See [template.Template.Render] for what data
// may be. [WithTemplateOptions] and [WithLimits] apply; the report lists what
// was missing or left out.
func RenderTemplate(path string, data any, out string, opts ...Option) (*template.Report, error) {
	return RenderTemplateContext(context.Background(), path, data, out, opts...)
}

// RenderTemplateContext is [RenderTemplate], abandoned with the error of ctx
// when ctx is done.
func RenderTemplateContext(ctx context.Context, path string, data any, out string, opts ...Option) (*template.Report, error) {
	c := newConfig(opts)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	to := c.output
	if to == format.Unknown && filepath.Ext(out) != "" {
		if to = format.ByExtension(out); to == format.Unknown {
			return nil, diag.NewError(diag.ErrUnsupported, "unsupported.extension", diag.Location{},
				"no format has the extension "+filepath.Ext(out))
		}
	}
	topts := c.template
	if c.lim != (diag.Limits{}) {
		topts = append([]template.Option{template.WithLimits(template.Limits{File: c.lim})}, topts...)
	}
	switch to {
	case format.Unknown:
	case format.DOCX, format.DOCM, format.DOTX, format.DOTM,
		format.XLSX, format.XLSM, format.XLTX, format.XLTM,
		format.PPTX, format.PPTM, format.POTX, format.POTM, format.PPSX, format.PPSM:
		topts = append(topts, template.WithOutputFormat(to))
	default:
		return nil, unsupported(to, "rendered from a template")
	}
	t, err := template.Open(path, topts...)
	if err != nil {
		return nil, err
	}
	var report *template.Report
	err = atomicfile.Write(ctx, out, nil, func(w io.Writer) error {
		report, err = t.RenderContext(ctx, w, data)
		return err
	})
	if err != nil {
		return nil, err
	}
	return report, nil
}
