package document

import (
	"context"
	"io"

	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/hubsave"
	"recursiveai.org/go/onedocument/officecrypt"
)

// WithPassword opens an encrypted document. An encrypted file opened without a
// password, or with the wrong one, is an error matching [diag.ErrPassword]. The
// password is ignored for a file that is not encrypted. A document opened with a
// password is encrypted with it again, as agile encryption with AES-256, by
// every save that does not say otherwise; see [Document.SetEncryption]. Exporting
// to another format through that format's package is refused until the
// encryption is removed.
func WithPassword(password string) Option {
	return option(func(c *config) { c.password = password })
}

// Encryption returns what the document is encrypted with when saved, or nil if
// it is written unencrypted.
func (d *Document) Encryption() *officecrypt.Protection { return d.protection }

// SetEncryption sets what every later save encrypts the document with; nil
// writes it unencrypted.
func (d *Document) SetEncryption(p *officecrypt.Protection) { d.protection = p }

// WriteTo writes the document in the form it was read from, a zip package or Flat
// OPC, encrypted if [Document.Encryption] is set. Parts that were not edited are
// copied as they are. w is not closed.
func (d *Document) WriteTo(w io.Writer) (int64, error) {
	return d.WriteToContext(context.Background(), w)
}

// WriteToContext is [Document.WriteTo], abandoned between parts when ctx is done,
// with the error of ctx; what w has been given by then is incomplete. The
// options change the encryption of this write only.
func (d *Document) WriteToContext(ctx context.Context, w io.Writer, opts ...officecrypt.SaveOption) (int64, error) {
	if err := d.prepare(); err != nil {
		return 0, err
	}
	return hubsave.Write(ctx, w, officecrypt.Resolve(d.protection, opts...), d.pkg.Flat(), func(w io.Writer) (int64, error) {
		return d.pkg.WriteToContext(ctx, w)
	})
}

// WriteZipTo is [Document.WriteTo] as a zip package, whatever form the document was
// read from.
func (d *Document) WriteZipTo(w io.Writer, opts ...officecrypt.SaveOption) (int64, error) {
	if err := d.prepare(); err != nil {
		return 0, err
	}
	return hubsave.Write(context.Background(), w, officecrypt.Resolve(d.protection, opts...), false, d.pkg.WriteZipTo)
}

// WriteFlatTo is [Document.WriteTo] as a Flat OPC file, one XML document that
// holds every part. A Flat OPC file cannot be encrypted, so for a protected
// document this is an error matching [diag.ErrUnsupported] unless
// [officecrypt.WithoutEncryption] is given.
func (d *Document) WriteFlatTo(w io.Writer, opts ...officecrypt.SaveOption) (int64, error) {
	if err := d.prepare(); err != nil {
		return 0, err
	}
	return hubsave.Write(context.Background(), w, officecrypt.Resolve(d.protection, opts...), true, d.pkg.WriteFlatTo)
}

// SaveFile writes the document to a temporary file beside path and renames it over
// path, so a failure leaves an existing file as it was. path may be the file
// that was opened.
//
// The extension of path picks the kind of file: .docx, .docm, .dotx or .dotm, or .xml for Flat OPC.
// Without an extension the document keeps the format and form it has. Any other
// extension is an error matching [diag.ErrUnsupported], and nothing is written.
// The format of the document itself is not changed.
//
// The file is encrypted if [Document.Encryption] is set, unless the options say
// otherwise: [officecrypt.WithEncryption] or [officecrypt.WithoutEncryption].
func (d *Document) SaveFile(path string, opts ...officecrypt.SaveOption) error {
	return d.SaveFileContext(context.Background(), path, opts...)
}

// SaveFileContext is [Document.SaveFile], abandoned when ctx is done, with the
// error of ctx; the file at path is then left as it was.
func (d *Document) SaveFileContext(ctx context.Context, path string, opts ...officecrypt.SaveOption) (err error) {
	if err := d.prepare(); err != nil {
		return err
	}
	was := d.Format()
	to, flat, err := hubsave.Target(path, []format.Format{format.DOCX, format.DOCM, format.DOTX, format.DOTM}, was, d.pkg.Flat())
	if err != nil {
		return err
	}
	if to != was {
		ct := d.main.ContentType()
		if err := d.SetFormat(to); err != nil {
			return err
		}
		defer func() {
			if e := d.main.SetContentType(ct); err == nil {
				err = e
			}
		}()
	}
	return hubsave.File(ctx, path, d.pkg, officecrypt.Resolve(d.protection, opts...), flat)
}

// usable reports the zero value.
func (d *Document) usable() error {
	if d.pkg == nil {
		return invalid("docx.zero-value", "the Document was made by neither New nor Open")
	}
	return nil
}

func (d *Document) prepare() error {
	if err := d.usable(); err != nil {
		return err
	}
	return d.flush()
}
