package presentation

import (
	"context"
	"io"

	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/hubsave"
	"recursiveai.org/go/onedocument/officecrypt"
)

// WithPassword opens an encrypted presentation. An encrypted file opened without a
// password, or with the wrong one, is an error matching [diag.ErrPassword]. The
// password is ignored for a file that is not encrypted. A presentation opened with a
// password is encrypted with it again, as agile encryption with AES-256, by
// every save that does not say otherwise; see [Presentation.SetEncryption]. Exporting
// to another format through that format's package is refused until the
// encryption is removed.
func WithPassword(password string) Option {
	return option(func(c *config) { c.password = password })
}

// Encryption returns what the presentation is encrypted with when saved, or nil if
// it is written unencrypted.
func (p *Presentation) Encryption() *officecrypt.Protection { return p.protection }

// SetEncryption sets what every later save encrypts the presentation with; nil
// writes it unencrypted.
func (p *Presentation) SetEncryption(with *officecrypt.Protection) { p.protection = with }

// WriteTo writes the presentation in the form it was read from, a zip package or Flat
// OPC, encrypted if [Presentation.Encryption] is set. Parts that were not edited are
// copied as they are. w is not closed.
func (p *Presentation) WriteTo(w io.Writer) (int64, error) {
	return p.WriteToContext(context.Background(), w)
}

// WriteToContext is [Presentation.WriteTo], abandoned between parts when ctx is done,
// with the error of ctx; what w has been given by then is incomplete. The
// options change the encryption of this write only.
func (p *Presentation) WriteToContext(ctx context.Context, w io.Writer, opts ...officecrypt.SaveOption) (int64, error) {
	if err := p.prepare(); err != nil {
		return 0, err
	}
	return hubsave.Write(ctx, w, officecrypt.Resolve(p.protection, opts...), p.pkg.Flat(), func(w io.Writer) (int64, error) {
		return p.pkg.WriteToContext(ctx, w)
	})
}

// WriteZipTo is [Presentation.WriteTo] as a zip package, whatever form the presentation was
// read from.
func (p *Presentation) WriteZipTo(w io.Writer, opts ...officecrypt.SaveOption) (int64, error) {
	if err := p.prepare(); err != nil {
		return 0, err
	}
	return hubsave.Write(context.Background(), w, officecrypt.Resolve(p.protection, opts...), false, p.pkg.WriteZipTo)
}

// WriteFlatTo is [Presentation.WriteTo] as a Flat OPC file, one XML document that
// holds every part. A Flat OPC file cannot be encrypted, so for a protected
// presentation this is an error matching [diag.ErrUnsupported] unless
// [officecrypt.WithoutEncryption] is given.
func (p *Presentation) WriteFlatTo(w io.Writer, opts ...officecrypt.SaveOption) (int64, error) {
	if err := p.prepare(); err != nil {
		return 0, err
	}
	return hubsave.Write(context.Background(), w, officecrypt.Resolve(p.protection, opts...), true, p.pkg.WriteFlatTo)
}

// SaveFile writes the presentation to a temporary file beside path and renames it over
// path, so a failure leaves an existing file as it was. path may be the file
// that was opened.
//
// The extension of path picks the kind of file: .pptx, .pptm, .potx, .potm, .ppsx, .ppsm or .ppam, or .xml for Flat OPC.
// Without an extension the presentation keeps the format and form it has. Any other
// extension is an error matching [diag.ErrUnsupported], and nothing is written.
// The format of the presentation itself is not changed.
//
// The file is encrypted if [Presentation.Encryption] is set, unless the options say
// otherwise: [officecrypt.WithEncryption] or [officecrypt.WithoutEncryption].
func (p *Presentation) SaveFile(path string, opts ...officecrypt.SaveOption) error {
	return p.SaveFileContext(context.Background(), path, opts...)
}

// SaveFileContext is [Presentation.SaveFile], abandoned when ctx is done, with
// the error of ctx; a file that was at path is then as it was.
func (p *Presentation) SaveFileContext(ctx context.Context, path string, opts ...officecrypt.SaveOption) (err error) {
	if err := p.prepare(); err != nil {
		return err
	}
	var family []format.Format
	for _, t := range mainTypes {
		family = append(family, t.f)
	}
	was := p.Format()
	to, flat, err := hubsave.Target(path, family, was, p.pkg.Flat())
	if err != nil {
		return err
	}
	if to != was {
		ct := p.main.ContentType()
		if err := p.SetFormat(to); err != nil {
			return err
		}
		defer func() {
			if e := p.main.SetContentType(ct); err == nil {
				err = e
			}
		}()
	}
	return hubsave.File(ctx, path, p.pkg, officecrypt.Resolve(p.protection, opts...), flat)
}

// usable reports the zero value.
func (p *Presentation) usable() error {
	if p.pkg == nil {
		return p.invalid("pptx.zero-value", "the Presentation was made by neither New nor Open")
	}
	return nil
}

func (p *Presentation) prepare() error {
	if err := p.usable(); err != nil {
		return err
	}
	p.flush()
	return nil
}
