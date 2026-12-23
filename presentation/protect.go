package presentation

import (
	"encoding/base64"
	"strconv"

	"recursiveai.org/go/onedocument/officecrypt"
)

// Protected reports whether changing the presentation asks for a password
// (p:modifyVerifier, ECMA-376 Part 1, 19.2.1.22).
func (p *Presentation) Protected() bool { return !p.Node().Child(nsP, "modifyVerifier").IsZero() }

// Protect asks for password before the presentation may be changed. This
// encrypts nothing. The password is hashed with SHA-512, 100,000 iterations and
// a new salt unless the options of [officecrypt.NewPasswordHash] say otherwise.
func (p *Presentation) Protect(password string, opts ...officecrypt.Option) error {
	h, err := officecrypt.NewPasswordHash(password, opts...)
	if err != nil {
		return err
	}
	if err := p.Unprotect(); err != nil {
		return err
	}
	n, err := p.ensureChild(p.Node(), nsP, "p", "modifyVerifier", presentationOrder)
	if err != nil {
		return err
	}
	b64 := base64.StdEncoding.EncodeToString
	for _, a := range [][2]string{{"algorithmName", h.Algorithm}, {"hashValue", b64(h.Value)}, {"saltValue", b64(h.Salt)}, {"spinValue", strconv.Itoa(h.SpinCount)}} {
		if err := n.SetAttr("", a[0], a[1]); err != nil {
			return err
		}
	}
	return nil
}

// Unprotect removes the password; none is needed to do so.
func (p *Presentation) Unprotect() error {
	if n := p.Node().Child(nsP, "modifyVerifier"); !n.IsZero() {
		return n.Remove()
	}
	return nil
}

// CheckPassword reports whether password is the one that protects the
// presentation: nil if it does or no password is set, an error matching
// [diag.ErrPassword] if not.
func (p *Presentation) CheckPassword(password string) error {
	n := p.Node().Child(nsP, "modifyVerifier")
	if n.IsZero() {
		return nil
	}
	h := officecrypt.PasswordHash{Algorithm: attr(n, "algorithmName")}
	value, salt, count := attr(n, "hashValue"), attr(n, "saltValue"), attr(n, "spinValue")
	if h.Algorithm == "" {
		sid, _ := strconv.Atoi(attr(n, "cryptAlgorithmSid"))
		h.Algorithm = officecrypt.HashAlgorithmName(sid)
		value, salt, count = attr(n, "hashData"), attr(n, "saltData"), attr(n, "spinCount")
	}
	var err error
	if h.Value, err = base64.StdEncoding.DecodeString(value); err != nil {
		return p.invalid("pptx.password-hash", "the stored hash is not base64")
	}
	if h.Salt, err = base64.StdEncoding.DecodeString(salt); err != nil {
		return p.invalid("pptx.password-hash", "the stored salt is not base64")
	}
	if h.SpinCount, err = strconv.Atoi(count); err != nil {
		return p.invalid("pptx.password-hash", "the stored spin count is not a number")
	}
	return h.Verify(password, officecrypt.WithLimits(p.lim))
}
