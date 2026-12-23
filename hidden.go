package onedocument

import (
	"bytes"
	"context"
	"errors"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/inspect"
	"recursiveai.org/go/onedocument/redact"
)

// converter reads other formats into Office Open XML through [Open].
type converter struct{ opts []Option }

// Converter returns a converter for [inspect.WithConverter] and
// [redact.Plan] that reads every format [Open] reads and writes it as the
// Office Open XML format of its kind, with macros only when the file holds
// them. [Inspect], [Sanitize] and [Redact] use it already. What it gives is
// not encrypted, so that it can be read.
func Converter(opts ...Option) inspect.Converter { return converter{opts} }

func (v converter) Convert(data []byte, from format.Format, lim diag.Limits) ([]byte, *diag.LossReport, error) {
	return v.ConvertContext(context.Background(), data, from, lim)
}

// ConvertContext implements [inspect.ContextConverter].
func (v converter) ConvertContext(ctx context.Context, data []byte, _ format.Format, lim diag.Limits) ([]byte, *diag.LossReport, error) {
	c := newConfig(v.opts)
	c.lim = lim
	f, err := open(ctx, bytes.NewReader(data), int64(len(data)), c)
	if err != nil {
		return nil, nil, err
	}
	// What is converted is for reading by inspection and redaction.
	f.model.SetEncryption(nil)
	to, macros := format.DOCX, format.DOCM
	switch f.Kind() {
	case format.Spreadsheet:
		to, macros = format.XLSX, format.XLSM
	case format.Presentation:
		to, macros = format.PPTX, format.PPTM
	}
	// Macros are what inspection and sanitising look for: they stay.
	if f.hasMacros() {
		to = macros
	}
	var out bytes.Buffer
	saved, err := f.write(ctx, &out, to, nil)
	if errors.Is(err, diag.ErrUnsupported) {
		out.Reset()
		if s, e := f.write(ctx, &out, macros, nil); e == nil {
			saved, err = s, nil
		}
	}
	if err != nil {
		return nil, nil, err
	}
	losses := &diag.LossReport{}
	losses.Merge(f.losses)
	losses.Merge(saved)
	if losses.Lossless() {
		losses = nil
	}
	return out.Bytes(), losses, nil
}

func withConverter(opts []inspect.Option) []inspect.Option {
	return append([]inspect.Option{inspect.WithConverter(Converter())}, opts...)
}

// packageName refuses an output name that promises a format which will not be
// written.
func packageName(path string) error {
	switch to := format.ByExtension(path); to {
	case format.Unknown,
		format.DOCX, format.DOCM, format.DOTX, format.DOTM,
		format.XLSX, format.XLSM, format.XLTX, format.XLTM, format.XLAM,
		format.PPTX, format.PPTM, format.POTX, format.POTM, format.PPSX, format.PPSM, format.PPAM:
		return nil
	default:
		return unsupported(to, "written here: the result is Office Open XML")
	}
}

// Inspect reports the hidden and personal content of the file at path, in any
// format [Open] reads. It is [inspect.InspectFile] with [Converter]; what a
// conversion does not carry over is listed in the result's Losses and is not
// examined. It takes a path; package inspect also takes the bytes of a file.
func Inspect(path string, opts ...inspect.Option) (*inspect.Inspection, error) {
	return InspectContext(context.Background(), path, opts...)
}

// InspectContext is [Inspect] that ends with the error of ctx once ctx is done.
func InspectContext(ctx context.Context, path string, opts ...inspect.Option) (*inspect.Inspection, error) {
	return inspect.InspectFileContext(ctx, path, withConverter(opts)...)
}

// Sanitize removes hidden and personal content from the file at in, in any
// format [Open] reads, and writes the result to out, which is replaced only on
// success. The result is Office Open XML, so a name of another format for out
// is refused. It is [inspect.SanitizeFile] with [Converter]. Both arguments
// are paths; [inspect.Sanitize] takes the bytes of a file.
func Sanitize(in, out string, opts ...inspect.Option) (*inspect.Report, error) {
	return SanitizeContext(context.Background(), in, out, opts...)
}

// SanitizeContext is [Sanitize] that ends with the error of ctx once ctx is
// done, leaving out as it was.
func SanitizeContext(ctx context.Context, in, out string, opts ...inspect.Option) (*inspect.Report, error) {
	if err := packageName(out); err != nil {
		return nil, err
	}
	return inspect.SanitizeFileContext(ctx, in, out, withConverter(opts)...)
}

// Redact removes what the plan names from the file at in, in any format [Open]
// reads, and writes the result to out, which must be another file. The result
// is Office Open XML, so a name of another format for out is refused. It is
// [redact.RedactFile], with [Converter] unless the plan names another: nothing is
// written when the result could not be verified, unless the plan allows it.
// Both arguments are paths; [redact.Redact] takes the bytes of a file.
func Redact(in, out string, plan redact.Plan) (*redact.Report, error) {
	return RedactContext(context.Background(), in, out, plan)
}

// RedactContext is [Redact] that ends with the error of ctx once ctx is done,
// leaving out as it was.
func RedactContext(ctx context.Context, in, out string, plan redact.Plan) (*redact.Report, error) {
	if err := packageName(out); err != nil {
		return nil, err
	}
	if plan.Converter == nil {
		plan.Converter = Converter()
	}
	return redact.RedactFileContext(ctx, in, out, plan)
}
