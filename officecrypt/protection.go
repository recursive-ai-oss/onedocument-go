package officecrypt

import (
	"bytes"
	"context"
	"io"
	"slices"
)

// Protection is the password a file is written with, and how it is encrypted.
// A nil Protection means the file is not encrypted. The typed models of
// documents, workbooks and presentations hold one: it is set by opening an
// encrypted file, and every later save encrypts with it.
type Protection struct {
	password string
	options  []Option
}

// NewProtection returns the protection by a password. The options say how to
// encrypt, as for [Encrypt]; without any it is agile encryption with AES-256
// and SHA-512. An empty password protects nothing, so saving with it fails with
// an error matching [diag.ErrInvalid] rather than write a file that only looks
// protected.
func NewProtection(password string, opts ...Option) *Protection {
	return &Protection{password, slices.Clone(opts)}
}

// Password returns the password.
func (p *Protection) Password() string { return p.password }

// Options returns the options of encryption.
func (p *Protection) Options() []Option { return slices.Clone(p.options) }

// Seal writes the Office Open XML package pkg to w encrypted, as
// [EncryptContext] does.
func (p *Protection) Seal(ctx context.Context, w io.Writer, pkg []byte) error {
	if p.password == "" {
		return invalid("the password is empty")
	}
	return EncryptContext(ctx, w, bytes.NewReader(pkg), int64(len(pkg)), p.password, p.options...)
}

// SaveOption says, for one save, whether and how the file is encrypted.
// Without one, a file is written as its model says: encrypted if it was opened
// with a password.
type SaveOption interface {
	applySave(*Protection) *Protection
}

type saveOption func(*Protection) *Protection

func (f saveOption) applySave(p *Protection) *Protection { return f(p) }

// WithEncryption encrypts what this save writes with the password, in place of
// the password the file was opened with; see [NewProtection].
func WithEncryption(password string, opts ...Option) SaveOption {
	p := NewProtection(password, opts...)
	return saveOption(func(*Protection) *Protection { return p })
}

// WithoutEncryption writes this save unencrypted, whatever the file was opened
// with.
func WithoutEncryption() SaveOption {
	return saveOption(func(*Protection) *Protection { return nil })
}

// Resolve returns the protection of a save: current, as the options change it.
func Resolve(current *Protection, opts ...SaveOption) *Protection {
	for _, o := range opts {
		current = o.applySave(current)
	}
	return current
}
