package spreadsheet

import (
	"context"
	"io"

	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/hubsave"
	"recursiveai.org/go/onedocument/officecrypt"
)

// WithPassword opens an encrypted workbook. An encrypted file opened without a
// password, or with the wrong one, is an error matching [diag.ErrPassword]. The
// password is ignored for a file that is not encrypted. A workbook opened with a
// password is encrypted with it again, as agile encryption with AES-256, by
// every save that does not say otherwise; see [Workbook.SetEncryption]. Exporting
// to another format through that format's package is refused until the
// encryption is removed.
func WithPassword(password string) Option {
	return option(func(c *config) { c.password = password })
}

// Encryption returns what the workbook is encrypted with when saved, or nil if
// it is written unencrypted.
func (w *Workbook) Encryption() *officecrypt.Protection { return w.protection }

// SetEncryption sets what every later save encrypts the workbook with; nil
// writes it unencrypted.
func (w *Workbook) SetEncryption(p *officecrypt.Protection) { w.protection = p }

// WriteTo writes the workbook in the form it was read from, a zip package or Flat
// OPC, encrypted if [Workbook.Encryption] is set. Parts that were not edited are
// copied as they are. out is not closed.
func (w *Workbook) WriteTo(out io.Writer) (int64, error) {
	return w.WriteToContext(context.Background(), out)
}

// WriteToContext is [Workbook.WriteTo], abandoned between parts when ctx is done,
// with the error of ctx; what out has been given by then is incomplete. The
// options change the encryption of this write only.
func (w *Workbook) WriteToContext(ctx context.Context, out io.Writer, opts ...officecrypt.SaveOption) (int64, error) {
	if err := w.prepare(); err != nil {
		return 0, err
	}
	return w.noteWrite(hubsave.Write(ctx, out, officecrypt.Resolve(w.protection, opts...), w.pkg.Flat(), func(out io.Writer) (int64, error) {
		return w.pkg.WriteToContext(ctx, out)
	}))
}

// WriteZipTo is [Workbook.WriteTo] as a zip package, whatever form the workbook was
// read from.
func (w *Workbook) WriteZipTo(out io.Writer, opts ...officecrypt.SaveOption) (int64, error) {
	if err := w.prepare(); err != nil {
		return 0, err
	}
	return w.noteWrite(hubsave.Write(context.Background(), out, officecrypt.Resolve(w.protection, opts...), false, w.pkg.WriteZipTo))
}

// WriteFlatTo is [Workbook.WriteTo] as a Flat OPC file, one XML document that
// holds every part. A Flat OPC file cannot be encrypted, so for a protected
// workbook this is an error matching [diag.ErrUnsupported] unless
// [officecrypt.WithoutEncryption] is given.
func (w *Workbook) WriteFlatTo(out io.Writer, opts ...officecrypt.SaveOption) (int64, error) {
	if err := w.prepare(); err != nil {
		return 0, err
	}
	return w.noteWrite(hubsave.Write(context.Background(), out, officecrypt.Resolve(w.protection, opts...), true, w.pkg.WriteFlatTo))
}

// SaveFile writes the workbook to a temporary file beside path and renames it over
// path, so a failure leaves an existing file as it was. path may be the file
// that was opened.
//
// The extension of path picks the kind of file: .xlsx, .xlsm, .xltx, .xltm or .xlam, or .xml for Flat OPC.
// Without an extension the workbook keeps the format and form it has. Any other
// extension is an error matching [diag.ErrUnsupported], and nothing is written.
// The format of the workbook itself is not changed.
//
// The file is encrypted if [Workbook.Encryption] is set, unless the options say
// otherwise: [officecrypt.WithEncryption] or [officecrypt.WithoutEncryption].
func (w *Workbook) SaveFile(path string, opts ...officecrypt.SaveOption) error {
	return w.SaveFileContext(context.Background(), path, opts...)
}

// SaveFileContext is [Workbook.SaveFile], abandoned between parts when ctx is
// done, with the context's error; an existing file is then left as it was and
// no temporary file remains.
func (w *Workbook) SaveFileContext(ctx context.Context, path string, opts ...officecrypt.SaveOption) (err error) {
	// Deferred first, so that it runs once the content type is put back.
	defer func() {
		if err == nil {
			w.wrote()
		}
	}()
	if err := w.prepare(); err != nil {
		return err
	}
	old := w.format
	family := []format.Format{format.XLSX, format.XLSM, format.XLTX, format.XLTM, format.XLAM}
	to, flat, err := hubsave.Target(path, family, old, w.pkg.Flat())
	if err != nil {
		return err
	}
	if to != old {
		ct := w.book.part.ContentType()
		if err := w.SetFormat(to); err != nil {
			return err
		}
		defer func() {
			w.format = old
			if e := w.book.part.SetContentType(ct); err == nil {
				err = e
			}
		}()
	}
	if err := hubsave.File(ctx, path, w.pkg, officecrypt.Resolve(w.protection, opts...), flat); err != nil {
		return err
	}
	w.path = path
	return nil
}

func (w *Workbook) usable() error {
	if w.pkg == nil {
		return invalid("xlsx.zero-value", "the Workbook was made by neither New nor Open")
	}
	return nil
}
