package onedocument

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/internal/paint"
	"recursiveai.org/go/onedocument/internal/refit"
	"recursiveai.org/go/onedocument/internal/unseal"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/template"
)

func invalid(msg string) error {
	return diag.NewError(diag.ErrInvalid, "format.invalid-call", diag.Location{}, msg)
}

// write writes the file in the format to, encrypted as its model says and the
// options change it.
func (f *File) write(ctx context.Context, w io.Writer, to format.Format, opts []officecrypt.SaveOption) (*diag.LossReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	save := codecs[to].save
	if save == nil {
		return nil, unsupported(to, "written")
	}
	f, dropped, err := f.withoutLegacyMacros(ctx, to)
	if err != nil {
		return nil, err
	}
	was := f.model.Encryption()
	protection := officecrypt.Resolve(was, opts...)
	switch {
	case isRendering(to):
		// Pages and text are new outputs, not saved copies; only a request to
		// encrypt one cannot be met.
		if err := unseal.Refuse(officecrypt.Resolve(nil, opts...), "files of format "+to.String()); err != nil {
			return nil, err
		}
		protection = nil
	case !canEncrypt(to):
		if err := unseal.Refuse(protection, "files of format "+to.String()); err != nil {
			return nil, err
		}
	}
	f.model.SetEncryption(protection)
	defer f.model.SetEncryption(was)
	report, err := save(ctx, f, w)
	if err == nil && dropped != nil {
		if report == nil {
			report = &diag.LossReport{}
		}
		report.Merge(dropped)
	}
	if report.Lossless() {
		report = nil
	}
	return report, err
}

func isRendering(to format.Format) bool {
	switch to {
	case format.PDF, format.SVG, format.PNG, format.JPEG, format.TIFF, format.WebP, format.Text:
		return true
	}
	return false
}

func canEncrypt(to format.Format) bool {
	switch to {
	case format.DOCX, format.DOCM, format.DOTX, format.DOTM,
		format.XLSX, format.XLSM, format.XLTX, format.XLTM, format.XLAM, format.XLSB, format.XLS,
		format.PPTX, format.PPTM, format.POTX, format.POTM, format.PPSX, format.PPSM, format.PPAM,
		format.ODT, format.OTT, format.ODS, format.OTS, format.ODP, format.OTP:
		return true
	}
	return false
}

// Write writes the file to w in the given format, which need not be the one it
// was read from. A format of another kind of file, and one that cannot be
// written, give an error matching [diag.ErrUnsupported]. A format without
// macros is refused while the file holds them: nothing is dropped unasked.
//
// The macros of a binary file (XLS, DOC, PPT) go with it into a format that
// holds them. Written to any other, it loses its VBA project and the report
// says so. Macros are never run.
//
// Delimited text is written as package csv writes it, with the delimiter it was
// read with when it is written in its own format.
//
// A file opened with a password is encrypted as [WithPassword] says; of the
// options, [WithEncryption], [WithoutEncryption] and those of painting apply.
//
// The report lists what the format could not carry over; it is nil when
// nothing was lost.
func (f *File) Write(w io.Writer, to format.Format, opts ...Option) (*diag.LossReport, error) {
	return f.WriteContext(context.Background(), w, to, opts...)
}

// WriteContext is [File.Write], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func (f *File) WriteContext(ctx context.Context, w io.Writer, to format.Format, opts ...Option) (*diag.LossReport, error) {
	c := newConfig(opts)
	report, err := f.painted(c).write(ctx, atomicfile.Writer(ctx, w), to, c.save)
	if e := ctx.Err(); e != nil {
		err = e
	}
	return report, err
}

// painted is the file with the painting options of one call, if it has any.
func (f *File) painted(c config) *File {
	if !c.paint.set {
		return f
	}
	this := *f
	this.paint = c.paint
	return &this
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
// opened.
//
// A file opened with a password is encrypted with it again, as [WithPassword]
// says, unless [WithEncryption] or [WithoutEncryption] is given. PDF files,
// pictures and plain text are new outputs and are not encrypted; a format that
// cannot be encrypted is refused without [WithoutEncryption].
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
	return f.painted(c).saveAs(ctx, path, to, c.save)
}

func (f *File) saveAs(ctx context.Context, path string, to format.Format, opts []officecrypt.SaveOption) (report *diag.LossReport, err error) {
	err = atomicfile.Write(ctx, path, f.source, func(w io.Writer) error {
		report, err = f.write(ctx, w, to, opts)
		return err
	})
	if err != nil {
		return nil, err
	}
	return report, nil
}

// Save writes the file back to where [Open] read it from, in the format it was
// read in, encrypted again if it was. A file opened from memory or a reader has
// no such place, which is an error matching [diag.ErrInvalid].
func (f *File) Save() (*diag.LossReport, error) { return f.SaveContext(context.Background()) }

// SaveContext is [File.Save], abandoned when ctx is done.
func (f *File) SaveContext(ctx context.Context) (*diag.LossReport, error) {
	if f.path == "" {
		return nil, invalid("the file was not opened from a path")
	}
	return f.saveAs(ctx, f.path, f.format, nil)
}

// Convert reads the file at in, whatever it holds, and writes it to out as
// [File.SaveFile] does: the format of out is told from its name, or given by
// [WithOutputFormat]. The report lists what was lost; it is nil when nothing
// was.
//
// The VBA project of a binary file (XLS, DOC, PPT) is carried into a
// macro-enabled format, such as XLSM, DOCM or PPTM, and into the Flat OPC
// forms. Converted to a format that holds no macros, the file loses the project
// and the report says so. A macro-enabled Office Open XML file is not converted
// to its form without macros: that is refused. Macros are never run.
//
// What is converted from a file opened with [WithPassword] to PDF, a picture or
// plain text is a new output and is not encrypted. Converted to another format
// that holds the file, it is encrypted with the same password. A format that
// cannot be encrypted, such as CSV or Markdown, is refused with an error
// matching [diag.ErrUnsupported] unless [WithoutEncryption] is given. See
// [WithPassword].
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

// RenderTemplate fills the template at path with data and writes the result to
// out, in the format the name of out or [WithOutputFormat] gives; without
// either, in the template's own. Any format [Convert] writes from the
// template's kind of file will do, such as PDF or PNG for a word-processing
// template: the document is filled first and then converted, and a workbook
// that is converted is calculated first. See [template.Template.Render] for
// what data may be.
//
// An encrypted template is opened with [WithPassword], and what is made from it
// follows the rule of that option: a document, workbook or presentation is
// encrypted with the same password, PDF files, pictures and plain text are not,
// and a format that cannot be encrypted is refused without
// [WithoutEncryption].
//
// Where the output is pages or pictures of a presentation, the autofit of each
// shape whose text the template writes is worked out again, as the scale and
// height the template records fit other text; the other shapes are painted as
// the file records them. An autofit chosen with [render.WithAutofit] in
// [WithRenderOptions] applies to every shape instead. A presentation written as
// a presentation keeps what the template records.
//
// [WithTemplateOptions], [WithLimits], [WithEncryption] and the options of
// painting, such as [WithFonts], apply too. The report lists what was missing
// or left out, including what a conversion could not carry over; look at it
// while a template is new, and before the result goes to someone else. For one
// filling saved in several formats, render into memory with
// [template.Template.Render] and save what [OpenBytes] makes of it.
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
	ext := filepath.Ext(out)
	to := c.output
	if to == format.Unknown && ext != "" && !strings.EqualFold(ext, ".xml") {
		if to = format.ByExtension(out); to == format.Unknown {
			return nil, diag.NewError(diag.ErrUnsupported, "unsupported.extension", diag.Location{},
				"no format has the extension "+ext)
		}
	}
	topts := slices.Clip(c.template)
	if c.lim != (diag.Limits{}) {
		topts = append([]template.Option{template.WithLimits(template.Limits{File: c.lim})}, topts...)
	}
	// What the template engine writes itself needs no conversion.
	direct := false
	switch to {
	case format.Unknown:
		direct = ext == ""
	case format.DOCX, format.DOCM, format.DOTX, format.DOTM,
		format.XLSX, format.XLSM, format.XLTX, format.XLTM,
		format.PPTX, format.PPTM, format.POTX, format.POTM, format.PPSX, format.PPSM:
		direct = true
		topts = append(topts, template.WithOutputFormat(to))
	default:
		if !CanSave(to) {
			return nil, unsupported(to, "written")
		}
	}
	if !direct {
		// A converted workbook has no application to calculate it.
		topts = append(topts, template.Recalculate())
	}
	file, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	in, err := unseal.Open(bytes.NewReader(file), int64(len(file)), c.password, c.lim)
	if err != nil {
		return nil, err
	}
	if in.Protection != nil {
		if file, err = io.ReadAll(io.NewSectionReader(in.R, 0, in.Size)); err != nil {
			return nil, err
		}
	}
	t, err := template.New(file, topts...)
	if err != nil {
		return nil, err
	}
	// The autofit a slide records fits the text it had. Pages painted from text
	// filled in now are fitted again, unless the caller chose an autofit.
	if !direct && !autofitChosen(c.paint.options) {
		ctx = refit.With(ctx, &refit.Shapes{})
	}
	var filled bytes.Buffer
	report, err := t.RenderContext(ctx, &filled, data)
	if err != nil {
		return nil, err
	}
	report.Defects = append(in.Defects, report.Defects...)
	if direct {
		protection := officecrypt.Resolve(in.Protection, c.save...)
		err := atomicfile.Write(ctx, out, nil, func(w io.Writer) error {
			if protection != nil {
				return protection.Seal(ctx, w, filled.Bytes())
			}
			_, err := w.Write(filled.Bytes())
			return err
		})
		if err != nil {
			return nil, err
		}
		return report, nil
	}
	f, err := open(ctx, bytes.NewReader(filled.Bytes()), int64(filled.Len()), config{lim: c.lim, paint: c.paint})
	if err != nil {
		return nil, err
	}
	f.model.SetEncryption(in.Protection)
	if to, err = f.target(out, c); err != nil {
		return nil, err
	}
	losses, err := f.saveAs(ctx, out, to, c.save)
	if err != nil {
		return nil, err
	}
	for _, l := range losses.Losses() {
		var at diag.Location
		if len(l.Locations) > 0 {
			at = l.Locations[0]
		}
		report.Defects = append(report.Defects, diag.Defect{Code: l.Code, Severity: diag.Dropped, Message: l.Message, Location: at})
	}
	return report, nil
}

// autofitChosen reports whether the options of painting set an autofit.
func autofitChosen(options []render.Option) bool {
	c, err := paint.NewConfig(options)
	return err == nil && c.AutofitSet
}
